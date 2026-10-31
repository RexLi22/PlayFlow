package feed

import (
	"context"
	"time"
)

const (
	DefaultFeedLimit = 10
	MaxFeedLimit     = 50
)

type FeedService struct {
	repo *FeedRepo
}

func NewFeedService(repo *FeedRepo) *FeedService {
	return &FeedService{repo: repo}
}

func (fs *FeedService) ListLatest(
	ctx context.Context,
	limit int,
	latestBefore time.Time,
) (*ListLatestResponse, error) {
	videos, err := fs.repo.ListLatest(ctx, limit+1, latestBefore)
	if err != nil {
		return nil, err
	}

	hasMore := len(videos) > limit
	if hasMore {
		videos = videos[:limit]
	}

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
	}, nil
}
