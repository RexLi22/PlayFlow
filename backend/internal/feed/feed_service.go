package feed

import (
	"container/heap"
	"context"
	"encoding/json"
	"feed-video/internal/social"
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

// ListByFollowing 读取当前登录用户的关注流。
//
// 热路径（Redis 可用且关注集合已建立）：
//  1. FollowingStreams 先 SMEMBERS 取关注作者集合；
//  2. 再一次 pipeline 取回收件箱流和每个关注作者的发件箱流；
//  3. 在 Go 里按 (score, member) 对多条有序流做 k-way merge；
//  4. 按 video_id 去重，按 (latest_time, latest_id) 过滤已读，
//     再按当前关注关系过滤取关后残留的收件箱条目；
//  5. 批量取视频实体与点赞状态，返回本页和下一页游标。
//
// 降级路径：
//   - Redis 不可用、pipeline 读取失败、关注集合缺失且修复失败时，
//     调用 listFollowingFromDB 走原来的 MySQL 查询；
//   - 关注集合为空时会先用 DB 判断是“真的没关注”还是“缓存被清空”，
//     后者会 SADD 重建后重试一次 FollowingStreams。
//
// 网络往返：Redis 热路径 3 次（SMEMBERS + pipeline + MGET 实体）；
// is_liked 仍需要 1 次 MySQL 批量查询，实体 L2 未命中时再加 1 次 MySQL。
func (fs *FeedService) ListByFollowing(
	ctx context.Context,
	limit int,
	latestBefore time.Time,
	latestID uint,
	viewerAccountID uint,
) (*ListByFollowingResponse, error) {
	if viewerAccountID == 0 {
		return &ListByFollowingResponse{VideoList: []FeedVideoItem{}}, nil
	}
	if fs.cache == nil {
		return fs.listFollowingFromDB(ctx, limit, latestBefore, latestID, viewerAccountID)
	}

	cursorScore, cursorMember, hasCursor := followingCursor(latestBefore, latestID)
	maxScore := "+inf"
	if hasCursor {
		maxScore = strconv.FormatInt(cursorScore, 10)
	} else if !latestBefore.IsZero() {
		// 旧客户端只传 latest_time：保持“严格早于该秒”
		maxScore = strconv.FormatInt(latestBefore.Unix()-1, 10)
	}

	fetchCount := int64(limit + 1)
	followingKey := social.FollowingKey(fs.cache, viewerAccountID)
	inboxKey := fs.cache.Key("feed:inbox:%d", viewerAccountID)
	outboxPrefix := fs.cache.Key("feed:outbox:")

	streams, err := fs.cache.FollowingStreams(
		ctx, followingKey, inboxKey, outboxPrefix, maxScore, fetchCount,
	)
	if err != nil {
		log.Printf("read following streams failed, fallback to mysql: %v", err)
		return fs.listFollowingFromDB(ctx, limit, latestBefore, latestID, viewerAccountID)
	}

	if len(streams.Following) == 0 {
		// 可能是真的没关注，也可能是关注 SET 被清空：用 DB 判断并修复一次
		ids, dbErr := fs.repo.ListFollowingIDs(ctx, viewerAccountID)
		if dbErr != nil {
			return nil, dbErr
		}
		if len(ids) == 0 {
			return &ListByFollowingResponse{VideoList: []FeedVideoItem{}}, nil
		}
		if addErr := fs.cache.SAdd(ctx, followingKey, ids...); addErr != nil {
			log.Printf("repair following cache failed: account=%d err=%v", viewerAccountID, addErr)
		}
		streams, err = fs.cache.FollowingStreams(
			ctx, followingKey, inboxKey, outboxPrefix, maxScore, fetchCount,
		)
		if err != nil || len(streams.Following) == 0 {
			return fs.listFollowingFromDB(ctx, limit, latestBefore, latestID, viewerAccountID)
		}
	}

	followingSet := make(map[uint]struct{}, len(streams.Following))
	for _, authorID := range streams.Following {
		followingSet[authorID] = struct{}{}
	}

	candidates, anyStreamFull := mergeFollowingStreams(
		streams, fetchCount, hasCursor, cursorScore, cursorMember,
	)

	valid := make([]*video.Video, 0, limit+1)
	consumed := 0
	for consumed < len(candidates) && len(valid) < limit+1 {
		end := consumed + limit + 1
		if end > len(candidates) {
			end = len(candidates)
		}

		ids := make([]uint, 0, end-consumed)
		for _, candidate := range candidates[consumed:end] {
			ids = append(ids, candidate.videoID)
		}

		videos, err := fs.videosByIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
		byID := make(map[uint]*video.Video, len(videos))
		for _, v := range videos {
			byID[v.ID] = v
		}

		for _, candidate := range candidates[consumed:end] {
			v := byID[candidate.videoID]
			if v == nil {
				continue
			}
			// 收件箱可能残留取关作者的旧条目；以当前关注关系为准
			if _, ok := followingSet[v.AuthorID]; !ok {
				continue
			}
			valid = append(valid, v)
			if len(valid) >= limit+1 {
				break
			}
		}
		consumed = end
	}

	hasMore := len(valid) > limit ||
		(len(valid) > 0 && (consumed < len(candidates) || anyStreamFull))
	if len(valid) > limit {
		valid = valid[:limit]
	}

	liked := fs.likedBy(ctx, viewerAccountID, valid)
	items := buildFeedItemsWithSeconds(valid, liked)

	var nextTime int64
	var nextID uint
	if len(valid) > 0 {
		last := valid[len(valid)-1]
		nextTime = last.CreateTime.Unix()
		nextID = last.ID
	}

	return &ListByFollowingResponse{
		VideoList: items,
		NextTime:  nextTime,
		NextID:    nextID,
		HasMore:   hasMore,
	}, nil
}

// followingCandidate 是 k-way merge 后的一条候选视频。
// score/member 保留原始 ZSET 排序信息，便于调试和后续扩展；
// 当前真正参与后续处理的是 videoID。
type followingCandidate struct {
	videoID uint
	score   int64
	member  string
}

// followingStreamHead 是堆里的一个“流头”：
// streamIndex 指向 mergeFollowingStreams 里的某条有序流，
// score/member 是该流当前尚未消费的最前面一条记录。
// 堆按 (score, member) 从大到小排列，保证每次弹出全流中最新的一条。
type followingStreamHead struct {
	streamIndex int
	score       int64
	member      string
}

// // followingStreamHeap 是多路归并用的最大堆，实现 container/heap.Interface。
// // 它不存完整数据，只存每条流的当前队首，因此堆大小等于流数量，
// // 而不是候选视频数量。
type followingStreamHeap []followingStreamHead

// Len 返回堆中还有剩余元素的流的数量。
func (h followingStreamHeap) Len() int { return len(h) }

// Less 定义最大堆顺序：score 大的优先；score 相同时 member 大的优先。
// member 是 20 位补零的视频 id，字典序与数值序一致。
func (h followingStreamHeap) Less(i, j int) bool {
	if h[i].score != h[j].score {
		return h[i].score > h[j].score
	}
	return h[i].member > h[j].member // 20 位补零，字典序 = 数值序
}

// Swap 交换两个堆元素，container/heap 内部维护堆性质时使用。
func (h followingStreamHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

// Push 把一条流的当前队首加入堆；container/heap 会调用它。
func (h *followingStreamHeap) Push(x any) {
	*h = append(*h, x.(followingStreamHead))
}

// Pop 取出并返回堆尾元素；container/heap 负责把堆顶换到堆尾后再调用它。
func (h *followingStreamHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}

// mergeFollowingStreams 把收件箱流和各作者发件箱流合并成一个全局有序的候选列表。
//
// 输入：
//   - streams：FollowingStreams 返回的关注集合、收件箱、各作者发件箱；
//     每条流内部已经按 score 倒序、同 score 按 member 倒序排好；
//   - fetchCount：每条流取了多少条（limit+1），用于判断“是否可能还有更多”；
//   - hasCursor/cursorScore/cursorMember：复合游标，
//     用来过滤上一页已经返回过的数据。
//
// 过程：
//  1. 把 inbox 和每个 outbox 组装成多条流，并把每条流的第一个元素放进最大堆；
//  2. 反复弹出堆顶（当前全局最新），把该流的指针后移，再把新队首压回堆；
//  3. 跳过游标范围内的数据（score > 游标，或 score 相同且 member >= 游标）；
//  4. 用 video_id 去重：同一条视频可能同时出现在收件箱和作者发件箱。
//
// 返回：
//   - candidates：按 (score, member) 全局倒序、去重后的候选；
//   - anyFull：是否至少有一条流取满了 fetchCount 条。
//     取满不代表一定还有更多，但用它来保守地设置 has_more，避免漏页。
func mergeFollowingStreams(
	streams *redis2.FollowingStreamsResult,
	fetchCount int64,
	hasCursor bool,
	cursorScore int64,
	cursorMember string,
) ([]followingCandidate, bool) {
	items := make([][]redis2.ScoredMember, 0, len(streams.Following)+1)
	anyFull := false

	if int64(len(streams.Inbox)) >= fetchCount {
		anyFull = true
	}
	items = append(items, streams.Inbox)
	for _, authorID := range streams.Following {
		members := streams.Outboxes[authorID]
		if int64(len(members)) >= fetchCount {
			anyFull = true
		}
		items = append(items, members)
	}

	h := make(followingStreamHeap, 0, len(items))
	for i := range items {
		if len(items[i]) == 0 {
			continue
		}
		score, member, ok := parseFollowingMember(items[i][0])
		if !ok {
			continue
		}
		heap.Push(&h, followingStreamHead{
			streamIndex: i,
			score:       score,
			member:      member,
		})
	}
	//建堆。此时堆里每个元素都是某条流当前最新的一条。
	heap.Init(&h)

	seen := make(map[uint]struct{})
	candidates := make([]followingCandidate, 0, int(fetchCount))

	for h.Len() > 0 {
		head := heap.Pop(&h).(followingStreamHead)

		// 这条流的指针后移，并把新头放回堆
		items[head.streamIndex] = items[head.streamIndex][1:]
		if len(items[head.streamIndex]) > 0 {
			next := items[head.streamIndex][0]
			if score, member, ok := parseFollowingMember(next); ok {
				heap.Push(&h, followingStreamHead{
					streamIndex: head.streamIndex,
					score:       score,
					member:      member,
				})
			}
		}
		if hasCursor {
			if head.score > cursorScore ||
				(head.score == cursorScore && head.member >= cursorMember) {
				continue
			}
		}

		videoID, ok := parseFollowingVideoID(head.member)
		if !ok {
			continue
		}
		if _, exists := seen[videoID]; exists {
			continue
		}
		seen[videoID] = struct{}{}
		candidates = append(candidates, followingCandidate{
			videoID: videoID,
			score:   head.score,
			member:  head.member,
		})
	}

	return candidates, anyFull
}

// parseFollowingMember 校验一条 ZSET 记录并转成 merge 需要的格式。
// score 是秒级时间戳，必须为正；member 是 20 位补零的 video_id，
// 必须能解析且非 0。非法记录（旧格式、脏数据、0 分）直接跳过，
// 不阻断整页。
func parseFollowingMember(member redis2.ScoredMember) (int64, string, bool) {
	if member.Score <= 0 {
		return 0, "", false
	}
	if _, ok := parseFollowingVideoID(member.Member); !ok {
		return 0, "", false
	}
	return int64(member.Score), member.Member, true
}

// // parseFollowingVideoID 把 ZSET 的 member 字符串解析成 video_id。
// // 解析失败或 id 为 0 返回 false，调用方跳过该条。
func parseFollowingVideoID(member string) (uint, bool) {
	id, err := strconv.ParseUint(member, 10, 64)
	if err != nil || id == 0 {
		return 0, false
	}
	return uint(id), true
}

// followingCursor 把请求里的 (latest_time, latest_id) 转成 merge 用的复合游标。
// latest_time 是秒级，latest_id 需要补零成 20 位 member。
//
// 只有两者都大于 0 才启用复合游标：
//   - 老客户端只传 latest_time 时返回 hasCursor=false，
//     由调用方把 maxScore 设为 latest_time-1，
//     保持“严格早于该秒”的旧语义；
//   - 首页两者都为 0，同样返回 hasCursor=false。
func followingCursor(latestBefore time.Time, latestID uint) (int64, string, bool) {
	if latestBefore.IsZero() || latestID == 0 {
		return 0, "", false
	}
	return latestBefore.Unix(), ZSetMember(latestID), true
}

// listFollowingFromDB 是关注流的数据库回退路径。
// 触发条件：Redis 客户端为 nil、Redis读取失败、
// 关注集合为空且重建后仍不可用。
//
// 行为：
//   - 多查一条（limit+1）判断 has_more；
//   - 排序与过滤由 FeedRepo.ListByFollowing 完成
//     （关注关系子查询 + 秒级复合游标 + create_time DESC, id DESC）；
//   - 点赞状态仍走 likedBy 批量查询。
//
// 注意：这是降级路径，不具备“收件箱/发件箱”的推送能力；
// 且 DB 的 create_time 有毫秒精度，与 ZSET 的秒级 (秒,id) 顺序
// 在同一秒内可能略有差异。
func (fs *FeedService) listFollowingFromDB(
	ctx context.Context,
	limit int,
	latestBefore time.Time,
	latestID uint,
	viewerAccountID uint,
) (*ListByFollowingResponse, error) {
	videos, err := fs.repo.ListByFollowing(
		ctx, limit+1, viewerAccountID, latestBefore, latestID,
	)
	if err != nil {
		return nil, err
	}

	hasMore := len(videos) > limit
	if hasMore {
		videos = videos[:limit]
	}

	liked := fs.likedBy(ctx, viewerAccountID, videos)

	var nextTime int64
	var nextID uint
	if len(videos) > 0 {
		last := videos[len(videos)-1]
		nextTime = last.CreateTime.Unix()
		nextID = last.ID
	}

	return &ListByFollowingResponse{
		VideoList: buildFeedItemsWithSeconds(videos, liked),
		NextTime:  nextTime,
		NextID:    nextID,
		HasMore:   hasMore,
	}, nil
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
