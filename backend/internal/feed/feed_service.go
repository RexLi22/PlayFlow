package feed

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	redis2 "feed-video/internal/middleware/redis"
	"feed-video/internal/video"

	gocache "github.com/patrickmn/go-cache"
	"golang.org/x/sync/singleflight"
)

const (
	DefaultFeedLimit = 10
	MaxFeedLimit     = 50

	timelineRebuildSize = 1000 // 重建时回填的条数，与时间线截断阈值一致

	// ZSET member 补零到 20 位，让同 score 下的字典序 = id 数值序
	timelineMemberWidth = 20

	// 实体缓存：L1 进程内 5 秒，L2 Redis 1 小时
	entityLocalTTL = 5 * time.Second
	entityRedisTTL = time.Hour
)

type FeedService struct {
	repo     *FeedRepo
	likeRepo *video.LikeRepo
	cache    *redis2.Client
	// L1：进程内缓存，避免同一进程内对同一批视频反复走 Redis + JSON 解析
	localCache *gocache.Cache
	//singleflight 的作用是：同一时刻、同一个 key 的并发调用，只让一个真正执行，其他等它的结果
	group    singleflight.Group
	cacheTTL time.Duration
}

func NewFeedService(repo *FeedRepo, likeRepo *video.LikeRepo, cache *redis2.Client) *FeedService {
	//gocache.New(entityLocalTTL, entityLocalTTL)第一个参数是默认过期时间，第二个是后台清理过期项的间隔
	return &FeedService{repo: repo, likeRepo: likeRepo, cache: cache,
		localCache: gocache.New(entityLocalTTL, entityLocalTTL), cacheTTL: 24 * time.Hour}
}

func (fs *FeedService) ListLatest(
	ctx context.Context,
	limit int,
	latestBefore time.Time,
	latestID uint,
	viewerAccountID uint,
) (*ListLatestResponse, error) {
	videos, hasMore, err := fs.listPage(ctx, limit, latestBefore, latestID)
	if err != nil {
		return nil, err
	}
	liked := fs.likedBy(ctx, viewerAccountID, videos)
	return buildListLatestResponse(videos, hasMore, liked), nil
}

// listPage 取一页视频（可能来自时间线、可能来自 MySQL、也可能是拼接结果）。
func (fs *FeedService) listPage(
	ctx context.Context,
	limit int,
	latestBefore time.Time,
	latestID uint,
) ([]*video.Video, bool, error) {
	if fs.cache != nil {
		rawIDs, err := fs.timelineIDs(ctx, limit+1, latestBefore, latestID)
		ids := timelineIDsToUint(rawIDs)
		switch {
		case err != nil:
			log.Printf("read timeline failed, fallback to mysql: %v", err)
		case len(ids) > limit:
			videos, err := fs.videosByIDs(ctx, ids[:limit])
			if err != nil {
				return nil, false, err
			}
			return videos, true, nil
		case len(ids) > 0:
			return fs.stitchCold(ctx, ids, limit, latestBefore, latestID)
		case latestBefore.IsZero():
			// 首页读到空时间线（Redis 被清空/刚上线）：用 MySQL 重建，本次仍走 MySQL
			fs.rebuildTimeline(ctx)
		}
	}

	return fs.coldPage(ctx, limit+1, latestBefore, limit, latestID)
}

// 从时间线取一页ID
func (fs *FeedService) timelineIDs(
	ctx context.Context,
	count int,
	latestBefore time.Time,
	latestID uint,
) ([]string, error) {
	cacheCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()

	key := fs.cache.Key("feed:global_timeline")

	// 首页，或调用方只给了时间：保持旧行为（同一毫秒内会跳过）
	if latestBefore.IsZero() || latestID == 0 {
		members, err := fs.cache.ZRevRangeByScoreWithScores(
			cacheCtx, key, timelineMaxScore(latestBefore), int64(count),
		)
		if err != nil {
			return nil, err
		}
		return membersToIDs(members), nil
	}

	cursorMillis := latestBefore.UnixMilli()
	cursorMember := timelineMember(latestID)

	// 先按游标毫秒（含）取一页：同一毫秒里 id 更大的属于"已经返回过"的，要丢掉
	fetch := count
	for {
		members, err := fs.cache.ZRevRangeByScoreWithScores(
			cacheCtx, key, strconv.FormatInt(cursorMillis, 10), int64(fetch),
		)
		if err != nil {
			return nil, err
		}

		ids := make([]string, 0, len(members))
		dropped := 0
		for _, m := range members {
			if int64(m.Score) == cursorMillis && m.Member >= cursorMember {
				dropped++
				continue
			}
			ids = append(ids, m.Member)
		}

		// 没有丢弃（正常情况）、时间线已取完、或已经凑够
		if dropped == 0 || len(members) < fetch || len(ids) >= count {
			if len(ids) > count {
				ids = ids[:count]
			}
			return ids, nil
		}

		// 被丢弃的同毫秒成员占了名额：多取 dropped 条，再筛一次
		fetch = count + dropped
	}
}

// stitchCold 把时间线的热区数据与 MySQL 的冷区数据拼成一页。
func (fs *FeedService) stitchCold(
	ctx context.Context,
	ids []uint,
	limit int,
	latestBefore time.Time,
	latestID uint,
) ([]*video.Video, bool, error) {
	hot, err := fs.videosByIDs(ctx, ids)
	if err != nil {
		return nil, false, err
	}

	if len(hot) == 0 {
		// 时间线里的 id 在库里都不存在（视频被删），当作时间线不可用
		return fs.coldPage(ctx, limit+1, latestBefore, limit, latestID)
	}

	// 冷区从热区最老一条之后继续：同毫秒要靠 id 兜底，不能再只用时间
	last := hot[len(hot)-1]
	remaining := limit - len(hot)

	cold, hasMore, err := fs.coldPage(ctx, remaining+1, last.CreateTime, remaining, last.ID)
	if err != nil {
		return nil, false, err
	}

	return append(hot, cold...), hasMore, nil
}

// rebuildTimeline 用 MySQL 最新的若干条视频重建时间线索引（幂等，ZAdd 覆盖同 member）。
func (fs *FeedService) rebuildTimeline(ctx context.Context) {
	_, err, _ := fs.group.Do("timeline-rebuild", func() (any, error) {
		videos, err := fs.repo.ListLatest(ctx, timelineRebuildSize, time.Time{}, 0)
		if err != nil {
			return nil, err
		}

		key := fs.cache.Key("feed:global_timeline")
		for _, v := range videos {
			if err := fs.cache.ZAdd(
				ctx,
				key,
				float64(v.CreateTime.UnixMilli()),
				timelineMember(v.ID),
			); err != nil {
				return nil, err
			}
		}

		log.Printf("timeline rebuilt from mysql: %d videos", len(videos))
		return len(videos), nil
	})
	if err != nil {
		log.Printf("rebuild timeline failed: %v", err)
	}
}

// coldPage 查冷区（MySQL）；同一批参数（count + 游标）的并发请求合并成一次查询。
func (fs *FeedService) coldPage(
	ctx context.Context,
	count int,
	latestBefore time.Time,
	limit int,
	latestID uint,
) ([]*video.Video, bool, error) {
	key := fmt.Sprintf("cold:%d:%d:%d", count, latestBefore.UnixMilli(), latestID)

	v, err, _ := fs.group.Do(key, func() (any, error) {
		return fs.repo.ListLatest(ctx, count, latestBefore, latestID)
	})
	if err != nil {
		return nil, false, err
	}

	videos := v.([]*video.Video)
	hasMore := len(videos) > limit
	if hasMore {
		videos = videos[:limit]
	}
	return videos, hasMore, nil
}

func timelineMaxScore(latestBefore time.Time) string {
	if latestBefore.IsZero() {
		return "+inf"
	}
	return strconv.FormatInt(latestBefore.UnixMilli()-1, 10)
}

// timelineIDsToUint 把时间线里的字符串 id 解析成 uint；解析失败的条目直接跳过。
func timelineIDsToUint(rawIDs []string) []uint {
	ids := make([]uint, 0, len(rawIDs))
	for _, raw := range rawIDs {
		if id, err := strconv.ParseUint(raw, 10, 64); err == nil {
			ids = append(ids, uint(id))
		}
	}
	return ids
}

func buildListLatestResponse(
	videos []*video.Video,
	hasMore bool,
	liked map[uint]bool,
) *ListLatestResponse {
	items := make([]FeedVideoItem, 0, len(videos))
	for _, v := range videos {
		items = append(items, FeedVideoItem{
			ID: v.ID,
			Author: FeedAuthor{
				ID:       v.AuthorID,
				Username: v.Username,
			},
			Title:       v.Title,
			Description: v.Description,
			PlayURL:     v.PlayURL,
			CoverURL:    v.CoverURL,
			CreateTime:  v.CreateTime.UnixMilli(),
			LikesCount:  v.LikesCount,
			IsLiked:     liked[v.ID],
		})
	}

	var nextTime int64
	var nextID uint
	if len(videos) > 0 {
		last := videos[len(videos)-1]
		nextTime = last.CreateTime.UnixMilli()
		nextID = last.ID
	}

	return &ListLatestResponse{
		VideoList: items,
		NextTime:  nextTime,
		NextID:    nextID,
		HasMore:   hasMore,
	}
}

// videosByIDs 按给定 id 的顺序返回视频；顺序与 ids 一致，查不到的 id 直接跳过。
// 读取顺序：L1 进程内缓存 → L2 Redis 批量 → L3 MySQL。
func (fs *FeedService) videosByIDs(ctx context.Context, ids []uint) ([]*video.Video, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	found := make(map[uint]*video.Video, len(ids))
	missed := make([]uint, 0, len(ids))

	// L1：进程内缓存
	for _, id := range ids {
		if cached, ok := fs.localCache.Get(entityLocalKey(id)); ok {
			if v, ok := cached.(video.Video); ok {
				found[id] = &v
				continue
			}
		}
		missed = append(missed, id)
	}

	// L2：Redis 批量取
	if len(missed) > 0 && fs.cache != nil {
		keys := make([]string, len(missed))
		for i, id := range missed {
			keys[i] = fs.cache.Key("video:entity:%d", id)
		}

		cacheCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		values, err := fs.cache.MGetBytes(cacheCtx, keys...)
		cancel()

		if err != nil {
			log.Printf("read video entity cache failed, fallback to mysql: %v", err)
		} else {
			stillMissed := make([]uint, 0, len(missed))
			for i, raw := range values {
				id := missed[i]

				var v video.Video
				if raw == nil {
					stillMissed = append(stillMissed, id)
					continue
				}
				if err := json.Unmarshal(raw, &v); err != nil {
					log.Printf("drop invalid video entity cache: id=%d err=%v", id, err)
					stillMissed = append(stillMissed, id)
					continue
				}

				found[id] = &v
				fs.localCache.Set(entityLocalKey(id), v, entityLocalTTL)
			}
			missed = stillMissed
		}
	}

	// L3：MySQL（一次 IN 查询，同批 id 的并发回源由 singleflight 合并）
	if len(missed) > 0 {
		loaded, err := fs.loadVideosFromMySQL(ctx, missed)
		if err != nil {
			return nil, err
		}
		for _, v := range loaded {
			found[v.ID] = v
		}
	}

	ordered := make([]*video.Video, 0, len(ids))
	for _, id := range ids {
		if v, ok := found[id]; ok {
			ordered = append(ordered, v)
		}
	}
	return ordered, nil
}

// loadVideosFromMySQL 回源 MySQL，并把结果回填 L1/L2。
func (fs *FeedService) loadVideosFromMySQL(ctx context.Context, ids []uint) ([]*video.Video, error) {
	v, err, _ := fs.group.Do(entityLoadKey(ids), func() (any, error) {
		videos, err := fs.repo.GetByIDs(ctx, ids)
		if err != nil {
			return nil, err
		}

		for _, v := range videos {
			snapshot := *v // 缓存里存值拷贝，避免和本次响应共享同一块内存
			encoded, err := json.Marshal(snapshot)
			if err != nil {
				log.Printf("marshal video entity failed: id=%d err=%v", snapshot.ID, err)
				continue
			}
			fs.localCache.Set(entityLocalKey(snapshot.ID), snapshot, entityLocalTTL)
			fs.writeEntityCache(snapshot.ID, encoded)
		}
		return videos, nil
	})
	if err != nil {
		return nil, err
	}
	return v.([]*video.Video), nil
}

// writeEntityCache 回写 L2；失败只记日志，不影响本次响应。
func (fs *FeedService) writeEntityCache(id uint, encoded []byte) {
	if fs.cache == nil {
		return
	}

	// 用独立 ctx：请求 ctx 此刻可能已被取消，但这份数据对后续请求仍然有用
	setCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	if err := fs.cache.SetBytes(setCtx, fs.cache.Key("video:entity:%d", id), encoded, entityRedisTTL); err != nil {
		log.Printf("write video entity cache failed: id=%d err=%v", id, err)
	}
}

// entityLoadKey 让“同一批 id”的并发回源合并；ids 顺序来自时间线，同一页的并发请求顺序一致。
func entityLoadKey(ids []uint) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatUint(uint64(id), 10)
	}
	return "entity-load:" + strings.Join(parts, ",")
}

// entityLocalKey 是 L1 的键；L1 不带 v1: 前缀，与 Redis 客户端解耦（Redis 禁用时 L1 仍可用）。
func entityLocalKey(id uint) string {
	return "video:entity:" + strconv.FormatUint(uint64(id), 10)
}

// timelineMember 把视频 id 编码成定长时间线成员。
// ZSET 的 member 是字符串，Redis 在 score 相同时按 member 的字典序排。而字典序和数值序不是一回事
// 补零后三种字符串长度相同，"逐字符比较"等价于"逐位比较数字"，字典序就等于数值序
func timelineMember(id uint) string {
	return fmt.Sprintf("%0*d", timelineMemberWidth, id)
}

func membersToIDs(members []redis2.ScoredMember) []string {
	ids := make([]string, 0, len(members))
	for _, m := range members {
		ids = append(ids, m.Member)
	}
	return ids
}

// likedBy 批量取"当前查看者赞过哪些视频"；匿名、无 likeRepo 或查询失败时返回 nil（全部 false）。
func (fs *FeedService) likedBy(
	ctx context.Context,
	viewerAccountID uint,
	videos []*video.Video,
) map[uint]bool {
	if viewerAccountID == 0 || fs.likeRepo == nil || len(videos) == 0 {
		return nil
	}

	ids := make([]uint, 0, len(videos))
	for _, v := range videos {
		ids = append(ids, v.ID)
	}

	liked, err := fs.likeRepo.BatchLiked(ctx, viewerAccountID, ids)
	if err != nil {
		log.Printf("load liked state failed, fallback to all false: %v", err)
		return nil
	}
	return liked
}

// ListByFollowing  viewerAccountID != 0 且 Redis 可用：
//
//		拼 key feed:listByFollowing:limit=%d:accountID=%d:before=%d
//	       GET 命中 → 直接返回整个响应（含 is_liked）
//	       未命中 → SETNX 抢锁 lock:<key>（500ms）
//	                  抢到：再 GET 一次；仍无 → 查 DB → 写缓存 24h → Unlock
//	                  没抢到：轮询 5 次 × 20ms 等别人写入 → 仍未命中 → 查 DB
//	       以上任一步 Redis 出错 → 落到 DB（结果尽力写缓存，失败忽略）
func (fs *FeedService) ListByFollowing(
	ctx context.Context,
	limit int,
	latestBefore time.Time,
	viewerAccountID uint,
) (*ListByFollowingResponse, error) {
	loadFromDB := func() (*ListByFollowingResponse, error) {
		videos, err := fs.repo.ListByFollowing(ctx, limit, viewerAccountID, latestBefore)
		if err != nil {
			return nil, err
		}
		hasMore := len(videos) == limit
		liked := fs.likedBy(ctx, viewerAccountID, videos)
		return buildListByFollowingResponse(videos, hasMore, liked), nil
	}

	var cacheKey string
	if viewerAccountID != 0 && fs.cache != nil {
		before := int64(0)
		if !latestBefore.IsZero() {
			before = latestBefore.Unix()
		}
		cacheKey = fs.cache.Key(
			"feed:listByFollowing:limit=%d:accountID=%d:before=%d",
			limit, viewerAccountID, before,
		)

		cacheCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()

		if b, err := fs.cache.GetBytes(cacheCtx, cacheKey); err == nil {
			var cached ListByFollowingResponse
			if err := json.Unmarshal(b, &cached); err == nil {
				return &cached, nil
			}
		} else if redis2.IsMiss(err) {
			lockKey := "lock:" + cacheKey
			token, locked, _ := fs.cache.Lock(cacheCtx, lockKey, 500*time.Millisecond)
			if locked {
				defer func() { _ = fs.cache.Unlock(context.Background(), lockKey, token) }()

				if b, err := fs.cache.GetBytes(cacheCtx, cacheKey); err == nil {
					var cached ListByFollowingResponse
					if err := json.Unmarshal(b, &cached); err == nil {
						return &cached, nil
					}
				} else {
					resp, err := loadFromDB()
					if err != nil {
						return nil, err
					}
					if b, err := json.Marshal(resp); err == nil {
						_ = fs.cache.SetBytes(cacheCtx, cacheKey, b, fs.cacheTTL)
					}
					return resp, nil
				}
			} else {
				for i := 0; i < 5; i++ {
					time.Sleep(20 * time.Millisecond)
					if b, err := fs.cache.GetBytes(cacheCtx, cacheKey); err == nil {
						var cached ListByFollowingResponse
						if err := json.Unmarshal(b, &cached); err == nil {
							return &cached, nil
						}
					}
				}
			}
		}
	}

	resp, err := loadFromDB()
	if err != nil {
		return nil, err
	}
	if cacheKey != "" {
		if b, err := json.Marshal(resp); err == nil {
			cacheCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
			defer cancel()
			_ = fs.cache.SetBytes(cacheCtx, cacheKey, b, fs.cacheTTL)
		}
	}
	return resp, nil
}

func buildListByFollowingResponse(
	videos []*video.Video,
	hasMore bool,
	liked map[uint]bool,
) *ListByFollowingResponse {
	items := make([]FeedVideoItem, 0, len(videos))
	for _, v := range videos {
		items = append(items, FeedVideoItem{
			ID: v.ID,
			Author: FeedAuthor{
				ID:       v.AuthorID,
				Username: v.Username,
			},
			Title:       v.Title,
			Description: v.Description,
			PlayURL:     v.PlayURL,
			CoverURL:    v.CoverURL,
			CreateTime:  v.CreateTime.Unix(), // 秒
			LikesCount:  v.LikesCount,
			IsLiked:     liked[v.ID],
		})
	}
	var nextTime int64
	if len(videos) > 0 {
		nextTime = videos[len(videos)-1].CreateTime.Unix()
	}

	return &ListByFollowingResponse{
		VideoList: items,
		NextTime:  nextTime,
		HasMore:   hasMore,
	}
}

func buildFeedItemsWithSeconds(videos []*video.Video, liked map[uint]bool) []FeedVideoItem {
	items := make([]FeedVideoItem, 0, len(videos))
	for _, v := range videos {
		items = append(items, FeedVideoItem{
			ID: v.ID,
			Author: FeedAuthor{
				ID:       v.AuthorID,
				Username: v.Username,
			},
			Title:       v.Title,
			Description: v.Description,
			PlayURL:     v.PlayURL,
			CoverURL:    v.CoverURL,
			CreateTime:  v.CreateTime.Unix(),
			LikesCount:  v.LikesCount,
			IsLiked:     liked[v.ID],
		})
	}
	return items
}

func (fs *FeedService) ListLikesCount(
	ctx context.Context,
	limit int,
	cursor *LikesCountCursor,
	viewerAccountID uint,
) (*ListLikesCountResponse, error) {
	videos, err := fs.repo.ListLikesCountWithCursor(ctx, limit, cursor)
	if err != nil {
		return nil, err
	}

	liked := fs.likedBy(ctx, viewerAccountID, videos)
	resp := &ListLikesCountResponse{
		VideoList: buildFeedItemsWithSeconds(videos, liked),
		HasMore:   len(videos) == limit,
	}

	if len(videos) > 0 {
		last := videos[len(videos)-1]
		nextLikesCountBefore := last.LikesCount
		nextIDBefore := last.ID
		resp.NextLikesCountBefore = &nextLikesCountBefore
		resp.NextIDBefore = &nextIDBefore
	}

	return resp, nil
}

func (fs *FeedService) ListByPopularity(
	ctx context.Context,
	limit int,
	reqAsOf int64,
	offset int,
	viewerAccountID uint,
	latestPopularity int64,
	latestBefore time.Time,
	latestIDBefore uint,
) (*ListByPopularityResponse, error) {
	// 路径 A：Redis 热榜（as_of + offset 稳定分页）
	if fs.cache != nil {
		asOf := time.Now().UTC().Truncate(time.Minute) //取当前 UTC 时间，并向下取整到整分钟（秒和纳秒归零）
		if reqAsOf > 0 {
			asOf = time.Unix(reqAsOf, 0).UTC().Truncate(time.Minute)
		}

		const win = 60
		keys := make([]string, 0, win)
		for i := 0; i < win; i++ {
			keys = append(keys, fs.cache.Key(
				"hot:video:1m:%s",
				asOf.Add(-time.Duration(i)*time.Minute).Format("200601021504"),
			))
		}
		// 同一个 as_of 的合并快照，翻页时复用；只留 2 分钟
		dest := fs.cache.Key("hot:video:merge:1m:%s", asOf.Format("200601021504"))
		opCtx, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
		defer cancel()

		exists, _ := fs.cache.Exists(opCtx, dest)
		if !exists {
			_ = fs.cache.ZUnionStore(opCtx, dest, keys, "SUM")
			_ = fs.cache.Expire(opCtx, dest, 2*time.Minute)
		}

		start := int64(offset)
		stop := start + int64(limit) - 1
		members, err := fs.cache.ZRevRange(opCtx, dest, start, stop)

		// 翻到快照末尾：返回空页，保留 as_of 供客户端识别
		if err == nil && len(members) == 0 && offset > 0 {
			return &ListByPopularityResponse{
				VideoList:  []FeedVideoItem{},
				AsOf:       asOf.Unix(),
				NextOffset: offset,
				HasMore:    false,
			}, nil
		}

		if err == nil && len(members) > 0 {
			ids := make([]uint, 0, len(members))
			for _, m := range members {
				u, parseErr := strconv.ParseUint(m, 10, 64)
				if parseErr == nil && u > 0 {
					ids = append(ids, uint(u))
				}
			}

			videos, loadErr := fs.repo.GetByIDs(ctx, ids)
			if loadErr == nil {
				byID := make(map[uint]*video.Video, len(videos))
				for _, v := range videos {
					byID[v.ID] = v
				}
				ordered := make([]*video.Video, 0, len(ids))
				for _, id := range ids {
					if v := byID[id]; v != nil {
						ordered = append(ordered, v)
					}
				}

				liked := fs.likedBy(ctx, viewerAccountID, ordered)
				items := buildFeedItemsWithSeconds(ordered, liked)
				resp := &ListByPopularityResponse{
					VideoList:  items,
					AsOf:       asOf.Unix(),
					NextOffset: offset + len(items),
					HasMore:    len(items) == limit,
				}
				if len(ordered) > 0 {
					last := ordered[len(ordered)-1]
					nextPopularity := last.Popularity
					nextBefore := last.CreateTime
					nextID := last.ID
					resp.NextLatestPopularity = &nextPopularity
					resp.NextLatestBefore = &nextBefore
					resp.NextLatestIDBefore = &nextID
				}
				return resp, nil
			}
		}
	}
	// 路径 B：MySQL 回退
	videos, err := fs.repo.ListByPopularity(ctx, limit, latestPopularity, latestBefore, latestIDBefore)
	if err != nil {
		return nil, err
	}

	liked := fs.likedBy(ctx, viewerAccountID, videos)
	resp := &ListByPopularityResponse{
		VideoList:  buildFeedItemsWithSeconds(videos, liked),
		AsOf:       0,
		NextOffset: 0,
		HasMore:    len(videos) == limit,
	}
	if len(videos) > 0 {
		last := videos[len(videos)-1]
		nextPopularity := last.Popularity
		nextBefore := last.CreateTime
		nextID := last.ID
		resp.NextLatestPopularity = &nextPopularity
		resp.NextLatestBefore = &nextBefore
		resp.NextLatestIDBefore = &nextID
	}
	return resp, nil
}

func (fs *FeedService) ListByTag(
	ctx context.Context,
	tagName string,
	limit int,
	viewerAccountID uint,
) ([]FeedVideoItem, error) {
	videos, err := fs.repo.ListByTag(ctx, tagName, limit)
	if err != nil {
		return nil, err
	}

	liked := fs.likedBy(ctx, viewerAccountID, videos)
	return buildFeedItemsWithSeconds(videos, liked), nil
}
