package game

import (
	"context"
	"log"
	"playflow/internal/middleware/rabbitmq"
	"time"

	redis2 "playflow/internal/middleware/redis"
)

type LikeService struct {
	likeRepo     *LikeRepo
	gameRepo     *GameRepo
	cache        *redis2.Client
	likeMQ       *rabbitmq.LikeMQ
	popularityMQ *rabbitmq.PopularityMQ
}

func NewLikeService(likeRepo *LikeRepo, gameRepo *GameRepo, cache *redis2.Client, likeMQ *rabbitmq.LikeMQ, popularityMQ *rabbitmq.PopularityMQ) *LikeService {
	return &LikeService{likeRepo: likeRepo, gameRepo: gameRepo, cache: cache, likeMQ: likeMQ, popularityMQ: popularityMQ}
}

// Like 优先入队异步落库；MQ 不可用则当场同步写。
func (s *LikeService) Like(ctx context.Context, accountID, gameID uint) (*LikeResponse, error) {
	if gameID == 0 {
		return nil, ErrInvalidGame
	}
	if _, err := s.gameRepo.GetGameByID(ctx, gameID); err != nil {
		return nil, err // ErrGameNotFound 原样上抛，交给 handler 映射 404
	}

	mysqlEnqueued := false
	if s.likeMQ != nil && s.likeMQ.Like(ctx, accountID, gameID) == nil {
		mysqlEnqueued = true
	}

	redisEnqueued := false
	if s.popularityMQ != nil && s.popularityMQ.Update(ctx, gameID, LikeHeat) == nil {
		redisEnqueued = true
	}

	if mysqlEnqueued && redisEnqueued {
		return &LikeResponse{Liked: true, Queued: true}, nil
	}

	// 关系/计数入队失败：当场同步写 MySQL
	if !mysqlEnqueued {
		if _, err := s.likeRepo.LikeGame(ctx, accountID, gameID); err != nil {
			return nil, err
		}
		s.invalidateEntity(ctx, gameID)
	}

	// 热度入队失败：当场更新 Redis
	if !redisEnqueued {
		UpdatePopularityCache(ctx, s.cache, gameID, LikeHeat)
	}

	return &LikeResponse{Liked: true, Queued: mysqlEnqueued}, nil
}

func (s *LikeService) Unlike(ctx context.Context, accountID, gameID uint) (*LikeResponse, error) {
	if gameID == 0 {
		return nil, ErrInvalidGame
	}
	if _, err := s.gameRepo.GetGameByID(ctx, gameID); err != nil {
		return nil, err
	}

	mysqlEnqueued := false
	if s.likeMQ != nil && s.likeMQ.Unlike(ctx, accountID, gameID) == nil {
		mysqlEnqueued = true
	}

	redisEnqueued := false
	if s.popularityMQ != nil && s.popularityMQ.Update(ctx, gameID, -LikeHeat) == nil {
		redisEnqueued = true
	}

	if mysqlEnqueued && redisEnqueued {
		return &LikeResponse{Liked: false, Queued: true}, nil
	}

	if !mysqlEnqueued {
		if _, err := s.likeRepo.UnlikeGame(ctx, accountID, gameID); err != nil {
			return nil, err
		}
		s.invalidateEntity(ctx, gameID)
	}

	if !redisEnqueued {
		UpdatePopularityCache(ctx, s.cache, gameID, -LikeHeat)
	}

	return &LikeResponse{Liked: false, Queued: mysqlEnqueued}, nil
}

// ApplyLike 供 worker 使用：落库 + 失效实体缓存；重复事件由唯一索引吸收。
func (s *LikeService) ApplyLike(ctx context.Context, accountID, gameID uint) error {
	if accountID == 0 || gameID == 0 {
		return nil
	}
	if _, err := s.likeRepo.LikeGame(ctx, accountID, gameID); err != nil {
		return err
	}
	s.invalidateEntity(ctx, gameID)
	return nil
}

func (s *LikeService) ApplyUnlike(ctx context.Context, accountID, gameID uint) error {
	if accountID == 0 || gameID == 0 {
		return nil
	}
	if _, err := s.likeRepo.UnlikeGame(ctx, accountID, gameID); err != nil {
		return err
	}
	s.invalidateEntity(ctx, gameID)
	return nil
}

// invalidateEntity 删掉 L2 实体缓存；L1 只有 5 秒 TTL，接受短暂旧值。
func (s *LikeService) invalidateEntity(ctx context.Context, gameID uint) {
	if s.cache == nil {
		return
	}
	cacheCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()

	if err := s.cache.Del(cacheCtx, s.cache.Key("game:entity:%d", gameID)); err != nil {
		log.Printf("invalidate game entity cache failed: id=%d err=%v", gameID, err)
	}
}

func (s *LikeService) IsLiked(ctx context.Context, accountID, gameID uint) (bool, error) {
	if gameID == 0 {
		return false, ErrInvalidGame
	}
	if accountID == 0 {
		return false, nil
	}
	return s.likeRepo.IsLiked(ctx, accountID, gameID)
}

func (s *LikeService) ListLikedGames(ctx context.Context, accountID uint) ([]Game, error) {
	return s.likeRepo.ListLikedGames(ctx, accountID)
}
