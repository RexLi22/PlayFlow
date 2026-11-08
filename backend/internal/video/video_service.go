package video

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	redis2 "feed-video/internal/middleware/redis"
)

var ErrInvalidVideo = errors.New("invalid video")

type VideoService struct {
	repo     *VideoRepo
	cache    *redis2.Client
	cacheTTL time.Duration
}

func NewVideoService(repo *VideoRepo, cache *redis2.Client) *VideoService {
	return &VideoService{repo: repo, cache: cache, cacheTTL: 5 * time.Minute}
}

func (vs *VideoService) Publish(
	ctx context.Context,
	video *Video,
) error {
	if video == nil {
		return fmt.Errorf("%w: video is required", ErrInvalidVideo)
	}

	if video.AuthorID == 0 || video.Username == "" {
		return fmt.Errorf(
			"%w: author is required",
			ErrInvalidVideo,
		)
	}

	video.Title = strings.TrimSpace(video.Title)
	video.PlayURL = strings.TrimSpace(video.PlayURL)
	video.CoverURL = strings.TrimSpace(video.CoverURL)

	if video.Title == "" ||
		utf8.RuneCountInString(video.Title) > 255 {
		return fmt.Errorf(
			"%w: title must contain 1 to 255 characters",
			ErrInvalidVideo,
		)
	}

	if utf8.RuneCountInString(video.Description) > 255 {
		return fmt.Errorf(
			"%w: description must not exceed 255 characters",
			ErrInvalidVideo,
		)
	}

	if video.PlayURL == "" ||
		utf8.RuneCountInString(video.PlayURL) > 255 {
		return fmt.Errorf(
			"%w: play_url must contain 1 to 255 characters",
			ErrInvalidVideo,
		)
	}

	if video.CoverURL == "" ||
		utf8.RuneCountInString(video.CoverURL) > 255 {
		return fmt.Errorf(
			"%w: cover_url must contain 1 to 255 characters",
			ErrInvalidVideo,
		)
	}

	_, err := vs.repo.CreateVideoWithOutbox(ctx, video, EventTypeVideoPublished)
	return err
}

func (vs *VideoService) GetDetail(
	ctx context.Context,
	id uint,
) (*Video, error) {
	if id == 0 {
		return nil, fmt.Errorf("%w: id is required", ErrInvalidVideo)
	}

	cacheKey := vs.cache.Key("video:detail:id=%d", id)

	getCached := func() (*Video, bool) {
		opCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()

		b, err := vs.cache.GetBytes(opCtx, cacheKey)
		if err != nil {
			return nil, false
		}
		var cached Video
		if err := json.Unmarshal(b, &cached); err != nil {
			return nil, false
		}
		return &cached, true
	}

	setCached := func(video *Video) {
		b, err := json.Marshal(video)
		if err != nil {
			return
		}
		opCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		_ = vs.cache.SetBytes(opCtx, cacheKey, b, vs.cacheTTL)
	}

	if vs.cache != nil {
		if v, ok := getCached(); ok {
			return v, nil
		}

		opCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		b, err := vs.cache.GetBytes(opCtx, cacheKey)
		cancel()
		if err == nil {
			var cached Video
			if err := json.Unmarshal(b, &cached); err == nil {
				return &cached, nil
			}
		} else if redis2.IsMiss(err) {
			lockKey := "lock:" + cacheKey
			lockCtx, lockCancel := context.WithTimeout(ctx, 50*time.Millisecond)
			token, locked, lockErr := vs.cache.Lock(lockCtx, lockKey, 2*time.Second)
			lockCancel()

			if lockErr == nil && locked {
				defer func() { _ = vs.cache.Unlock(context.Background(), lockKey, token) }()

				if v, ok := getCached(); ok {
					return v, nil
				}

				video, err := vs.repo.GetVideoByID(ctx, id)
				if err != nil {
					return nil, err
				}
				setCached(video)
				return video, nil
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

	video, err := vs.repo.GetVideoByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if vs.cache != nil {
		setCached(video)
	}
	return video, nil
}

func (vs *VideoService) ListByAuthorID(ctx context.Context, authorID uint) ([]Video, error) {
	return vs.repo.ListByAuthorID(ctx, authorID)
}
