package game

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	redis2 "playflow/internal/middleware/redis"
)

var ErrInvalidGame = errors.New("invalid game")

const DefaultCoverURL = "/static/default-cover.jpg"

type GameService struct {
	repo     *GameRepo
	cache    *redis2.Client
	cacheTTL time.Duration
}

func NewGameService(repo *GameRepo, cache *redis2.Client) *GameService {
	return &GameService{repo: repo, cache: cache, cacheTTL: 5 * time.Minute}
}

func (gs *GameService) Publish(
	ctx context.Context,
	game *Game, packageID uint,
) error {
	if game == nil {
		return fmt.Errorf("%w: game is required", ErrInvalidGame)
	}

	if game.AuthorID == 0 || game.Username == "" {
		return fmt.Errorf(
			"%w: author is required",
			ErrInvalidGame,
		)
	}

	game.Title = strings.TrimSpace(game.Title)
	game.CoverURL = strings.TrimSpace(game.CoverURL)

	if game.Title == "" ||
		utf8.RuneCountInString(game.Title) > 255 {
		return fmt.Errorf(
			"%w: title must contain 1 to 255 characters",
			ErrInvalidGame,
		)
	}

	if utf8.RuneCountInString(game.Description) > 255 {
		return fmt.Errorf(
			"%w: description must not exceed 255 characters",
			ErrInvalidGame,
		)
	}

	if game.CoverURL == "" {
		game.CoverURL = DefaultCoverURL
	}
	if utf8.RuneCountInString(game.CoverURL) > 255 {
		return fmt.Errorf(
			"%w: cover_url must not exceed 255 characters",
			ErrInvalidGame,
		)
	}

	_, err := gs.repo.CreateGameWithOutbox(ctx, game, packageID)
	return err
}

func (gs *GameService) GetDetail(
	ctx context.Context,
	id uint,
) (*Game, error) {
	if id == 0 {
		return nil, fmt.Errorf("%w: id is required", ErrInvalidGame)
	}

	cacheKey := gs.cache.Key("game:detail:id=%d", id)

	getCached := func() (*Game, bool) {
		opCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()

		b, err := gs.cache.GetBytes(opCtx, cacheKey)
		if err != nil {
			return nil, false
		}
		var cached Game
		if err := json.Unmarshal(b, &cached); err != nil {
			return nil, false
		}
		return &cached, true
	}

	setCached := func(game *Game) {
		b, err := json.Marshal(game)
		if err != nil {
			return
		}
		opCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		_ = gs.cache.SetBytes(opCtx, cacheKey, b, gs.cacheTTL)
	}

	if gs.cache != nil {
		if v, ok := getCached(); ok {
			return v, nil
		}

		opCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		b, err := gs.cache.GetBytes(opCtx, cacheKey)
		cancel()
		if err == nil {
			var cached Game
			if err := json.Unmarshal(b, &cached); err == nil {
				return &cached, nil
			}
		} else if redis2.IsMiss(err) {
			lockKey := "lock:" + cacheKey
			lockCtx, lockCancel := context.WithTimeout(ctx, 50*time.Millisecond)
			token, locked, lockErr := gs.cache.Lock(lockCtx, lockKey, 2*time.Second)
			lockCancel()

			if lockErr == nil && locked {
				defer func() { _ = gs.cache.Unlock(context.Background(), lockKey, token) }()

				if v, ok := getCached(); ok {
					return v, nil
				}

				game, err := gs.repo.GetGameByID(ctx, id)
				if err != nil {
					return nil, err
				}
				setCached(game)
				return game, nil
			}

			// 没抢到锁：等待其他请求回填缓存，最多约 100ms。
			for i := 0; i < 5; i++ {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(20 * time.Millisecond):
				}
				if v, ok := getCached(); ok {
					return v, nil
				}
			}
		}
	}

	game, err := gs.repo.GetGameByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if gs.cache != nil {
		setCached(game)
	}
	return game, nil
}

func (gs *GameService) ListByAuthorID(ctx context.Context, authorID uint) ([]Game, error) {
	return gs.repo.ListByAuthorID(ctx, authorID)
}

func (gs *GameService) listVersions(ctx context.Context, authorID, gameID uint) ([]versionInfo, error) {
	return gs.repo.listVersions(ctx, authorID, gameID)
}

func (gs *GameService) switchVersion(ctx context.Context, authorID, gameID, versionID uint, rollback bool) (GameVersion, error) {
	v, err := gs.repo.switchVersion(ctx, authorID, gameID, versionID, rollback)
	if err != nil {
		return GameVersion{}, err
	}
	// 详情包含当前版本指针，事务成功后再清理旧值。
	if cache := gs.cache; cache != nil {
		cacheCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		for _, key := range []string{cache.Key("game:detail:id=%d", gameID), cache.Key("game:entity:%d", gameID)} {
			if err := cache.Del(cacheCtx, key); err != nil {
				log.Printf("invalidate %s: %v", key, err)
			}
		}
	}
	return v, nil
}
