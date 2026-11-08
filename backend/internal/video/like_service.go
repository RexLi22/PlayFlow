package video

import (
	"context"
	"feed-video/internal/middleware/rabbitmq"
	"log"
	"time"

	redis2 "feed-video/internal/middleware/redis"
)

type LikeService struct {
	likeRepo     *LikeRepo
	videoRepo    *VideoRepo
	cache        *redis2.Client
	likeMQ       *rabbitmq.LikeMQ
	popularityMQ *rabbitmq.PopularityMQ
}

func NewLikeService(likeRepo *LikeRepo, videoRepo *VideoRepo, cache *redis2.Client, likeMQ *rabbitmq.LikeMQ, popularityMQ *rabbitmq.PopularityMQ) *LikeService {
	return &LikeService{likeRepo: likeRepo, videoRepo: videoRepo, cache: cache, likeMQ: likeMQ, popularityMQ: popularityMQ}
}

// Like 优先入队异步落库；MQ 不可用则当场同步写。
func (s *LikeService) Like(ctx context.Context, accountID, videoID uint) (*LikeResponse, error) {
	if videoID == 0 {
		return nil, ErrInvalidVideo
	}
	if _, err := s.videoRepo.GetVideoByID(ctx, videoID); err != nil {
		return nil, err // ErrVideoNotFound 原样上抛，交给 handler 映射 404
	}

	mysqlEnqueued := false
	if s.likeMQ != nil && s.likeMQ.Like(ctx, accountID, videoID) == nil {
		mysqlEnqueued = true
	}

	redisEnqueued := false
	if s.popularityMQ != nil && s.popularityMQ.Update(ctx, videoID, 1) == nil {
		redisEnqueued = true
	}

	if mysqlEnqueued && redisEnqueued {
		return &LikeResponse{Liked: true, Queued: true}, nil
	}

	// 关系/计数入队失败：当场同步写 MySQL
	if !mysqlEnqueued {
		if _, err := s.likeRepo.LikeVideo(ctx, accountID, videoID); err != nil {
			return nil, err
		}
		s.invalidateEntity(ctx, videoID)
	}

	// 热度入队失败：当场更新 Redis
	if !redisEnqueued {
		UpdatePopularityCache(ctx, s.cache, videoID, 1)
	}

	return &LikeResponse{Liked: true, Queued: mysqlEnqueued}, nil
}

func (s *LikeService) Unlike(ctx context.Context, accountID, videoID uint) (*LikeResponse, error) {
	if videoID == 0 {
		return nil, ErrInvalidVideo
	}
	if _, err := s.videoRepo.GetVideoByID(ctx, videoID); err != nil {
		return nil, err
	}

	mysqlEnqueued := false
	if s.likeMQ != nil && s.likeMQ.Unlike(ctx, accountID, videoID) == nil {
		mysqlEnqueued = true
	}

	redisEnqueued := false
	if s.popularityMQ != nil && s.popularityMQ.Update(ctx, videoID, -1) == nil {
		redisEnqueued = true
	}

	if mysqlEnqueued && redisEnqueued {
		return &LikeResponse{Liked: false, Queued: true}, nil
	}

	if !mysqlEnqueued {
		if _, err := s.likeRepo.UnlikeVideo(ctx, accountID, videoID); err != nil {
			return nil, err
		}
		s.invalidateEntity(ctx, videoID)
	}

	if !redisEnqueued {
		UpdatePopularityCache(ctx, s.cache, videoID, -1)
	}

	return &LikeResponse{Liked: false, Queued: mysqlEnqueued}, nil
}

// ApplyLike 供 worker 使用：落库 + 失效实体缓存；重复事件由唯一索引吸收。
func (s *LikeService) ApplyLike(ctx context.Context, accountID, videoID uint) error {
	if accountID == 0 || videoID == 0 {
		return nil
	}
	if _, err := s.likeRepo.LikeVideo(ctx, accountID, videoID); err != nil {
		return err
	}
	s.invalidateEntity(ctx, videoID)
	return nil
}

func (s *LikeService) ApplyUnlike(ctx context.Context, accountID, videoID uint) error {
	if accountID == 0 || videoID == 0 {
		return nil
	}
	if _, err := s.likeRepo.UnlikeVideo(ctx, accountID, videoID); err != nil {
		return err
	}
	s.invalidateEntity(ctx, videoID)
	return nil
}

// invalidateEntity 删掉 L2 实体缓存；L1 只有 5 秒 TTL，接受短暂旧值。
func (s *LikeService) invalidateEntity(ctx context.Context, videoID uint) {
	if s.cache == nil {
		return
	}
	cacheCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()

	if err := s.cache.Del(cacheCtx, s.cache.Key("video:entity:%d", videoID)); err != nil {
		log.Printf("invalidate video entity cache failed: id=%d err=%v", videoID, err)
	}
}

func (s *LikeService) IsLiked(ctx context.Context, accountID, videoID uint) (bool, error) {
	if videoID == 0 {
		return false, ErrInvalidVideo
	}
	if accountID == 0 {
		return false, nil
	}
	return s.likeRepo.IsLiked(ctx, accountID, videoID)
}

func (s *LikeService) ListLikedVideos(ctx context.Context, accountID uint) ([]Video, error) {
	return s.likeRepo.ListLikedVideos(ctx, accountID)
}
