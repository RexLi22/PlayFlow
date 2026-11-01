package feed

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"time"

	redis2 "feed-video/internal/middleware/redis"
	"feed-video/internal/video"

	"golang.org/x/sync/singleflight"
)

const (
	DefaultFeedLimit = 10
	MaxFeedLimit     = 50

	timelineRebuildSize = 1000 // 重建时回填的条数，与时间线截断阈值一致
)

type FeedService struct {
	repo  *FeedRepo
	cache *redis2.Client
	//singleflight 的作用是：同一时刻、同一个 key 的并发调用，只让一个真正执行，其他等它的结果
	group singleflight.Group
}

func NewFeedService(repo *FeedRepo, cache *redis2.Client, group singleflight.Group) *FeedService {
	return &FeedService{repo: repo, cache: cache, group: group}
}

func (fs *FeedService) ListLatest(
	ctx context.Context,
	limit int,
	latestBefore time.Time,
) (*ListLatestResponse, error) {
	videos, hasMore, err := fs.listPage(ctx, limit, latestBefore)
	if err != nil {
		return nil, err
	}
	return buildListLatestResponse(videos, hasMore), nil
}

// listPage 取一页视频（可能来自时间线、可能来自 MySQL、也可能是拼接结果）。
func (fs *FeedService) listPage(
	ctx context.Context,
	limit int,
	latestBefore time.Time,
) ([]*video.Video, bool, error) {
	if fs.cache != nil {
		ids, err := fs.timelineIDs(ctx, limit+1, latestBefore)
		switch {
		case err != nil:
			log.Printf("read timeline failed, fallback to mysql: %v", err)
		case len(ids) > limit:
			videos, err := fs.repo.GetByIDs(ctx, ids[:limit])
			if err != nil {
				return nil, false, err
			}
			return orderByIDs(videos, ids[:limit]), true, nil
		case len(ids) > 0:
			return fs.stitchCold(ctx, ids, limit, latestBefore)
		case latestBefore.IsZero():
			// 首页读到空时间线（Redis 被清空/刚上线）：用 MySQL 重建，本次仍走 MySQL
			fs.rebuildTimeline(ctx)
		}
	}

	return fs.coldPage(ctx, limit+1, latestBefore, limit)
}

// 从时间线取一页ID
func (fs *FeedService) timelineIDs(
	ctx context.Context,
	count int,
	latestBefore time.Time,
) ([]string, error) {
	cacheCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()

	return fs.cache.ZRevRangeByScore(
		cacheCtx,
		fs.cache.Key("feed:global_timeline"),
		timelineMaxScore(latestBefore),
		int64(count),
	)
}

// stitchCold 把时间线的热区数据与 MySQL 的冷区数据拼成一页。
func (fs *FeedService) stitchCold(
	ctx context.Context,
	ids []string,
	limit int,
	latestBefore time.Time,
) ([]*video.Video, bool, error) {
	fetched, err := fs.repo.GetByIDs(ctx, ids)
	if err != nil {
		return nil, false, err
	}

	hot := orderByIDs(fetched, ids)
	if len(hot) == 0 {
		// 时间线里的 id 在库里都不存在（视频被删），当作时间线不可用
		return fs.coldPage(ctx, limit+1, latestBefore, limit)
	}

	// 冷区游标 = 热区里最老一条的发布时间（严格更早才取，避免重复）
	coldBefore := hot[len(hot)-1].CreateTime
	remaining := limit - len(hot)

	cold, hasMore, err := fs.coldPage(ctx, remaining+1, coldBefore, remaining)
	if err != nil {
		return nil, false, err
	}

	return append(hot, cold...), hasMore, nil
}

// rebuildTimeline 用 MySQL 最新的若干条视频重建时间线索引（幂等，ZAdd 覆盖同 member）。
func (fs *FeedService) rebuildTimeline(ctx context.Context) {
	_, err, _ := fs.group.Do("timeline-rebuild", func() (any, error) {
		videos, err := fs.repo.ListLatest(ctx, timelineRebuildSize, time.Time{})
		if err != nil {
			return nil, err
		}

		key := fs.cache.Key("feed:global_timeline")
		for _, v := range videos {
			if err := fs.cache.ZAdd(
				ctx,
				key,
				float64(v.CreateTime.UnixMilli()),
				strconv.FormatUint(uint64(v.ID), 10),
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
) ([]*video.Video, bool, error) {
	key := fmt.Sprintf("cold:%d:%d", count, latestBefore.UnixMilli())

	v, err, _ := fs.group.Do(key, func() (any, error) {
		return fs.repo.ListLatest(ctx, count, latestBefore)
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

func orderByIDs(videos []*video.Video, ids []string) []*video.Video {
	byID := make(map[uint]*video.Video, len(videos))
	for _, v := range videos {
		byID[v.ID] = v
	}

	ordered := make([]*video.Video, 0, len(ids))
	for _, raw := range ids {
		id, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			continue
		}
		v, ok := byID[uint(id)]
		if !ok {
			continue
		}
		ordered = append(ordered, v)
	}
	return ordered
}

func buildListLatestResponse(
	videos []*video.Video,
	hasMore bool,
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
			IsLiked:     false,
		})
	}

	var nextTime int64
	if len(videos) > 0 {
		nextTime = videos[len(videos)-1].CreateTime.UnixMilli()
	}

	return &ListLatestResponse{
		VideoList: items,
		NextTime:  nextTime,
		HasMore:   hasMore,
	}
}
