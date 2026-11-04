package feed

import (
	"context"
	"feed-video/internal/social"
	"fmt"
	"time"

	"feed-video/internal/video"

	"gorm.io/gorm"
)

type FeedRepo struct {
	db *gorm.DB
}

func NewFeedRepo(db *gorm.DB) *FeedRepo {
	return &FeedRepo{db: db}
}

func (repo *FeedRepo) ListLatest(
	ctx context.Context,
	limit int,
	latestBefore time.Time,
	latestID uint,
) ([]*video.Video, error) {
	//0为长度，即当前没有元素，limit为容量
	videos := make([]*video.Video, 0, limit)

	query := repo.db.WithContext(ctx).
		Model(&video.Video{}).
		Order("create_time DESC, id DESC")
	//IsZero()用来判断这个时间是否是零值时间（即 time.Time{}，对应 0001-01-01 00:00:00 UTC）
	//第一页请求：没有"上一页最后一条的时间"，此时传 time.Time{}（零值），表示"从头开始取最新的"。
	//翻页请求：传上一页最后一条记录的 create_time，表示"取比这个时间更早的"。
	if !latestBefore.IsZero() {
		if latestID > 0 {
			query = query.Where("create_time < ? OR (create_time = ? and id < ?)",
				latestBefore, latestBefore, latestID)
		} else {
			query = query.Where("create_time < ?", latestBefore)
		}
	}

	if err := query.Limit(limit).Find(&videos).Error; err != nil {
		return nil, fmt.Errorf("list latest videos: %w", err)
	}
	return videos, nil
}

func (repo *FeedRepo) GetByIDs(
	ctx context.Context,
	ids []uint,
) ([]*video.Video, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	videos := make([]*video.Video, 0, len(ids))
	if err := repo.db.WithContext(ctx).
		Model(&video.Video{}).
		Where("id IN ?", ids).
		Find(&videos).Error; err != nil {
		return nil, fmt.Errorf("get videos by ids: %w", err)
	}
	return videos, nil
}

func (repo *FeedRepo) ListByFollowing(
	ctx context.Context,
	limit int,
	viewerAccountID uint,
	latestBefore time.Time,
) ([]*video.Video, error) {
	videos := make([]*video.Video, 0, limit)

	query := repo.db.WithContext(ctx).
		Model(&video.Video{}).
		Order("create_time DESC")

	if viewerAccountID > 0 {
		//子查询查关注了哪些人
		followingSubQuery := repo.db.WithContext(ctx).
			Model(&social.Social{}).
			Select("vlogger_id").
			Where("follower_id = ?", viewerAccountID)
		query = query.Where("author_id IN (?)", followingSubQuery)
	}

	if !latestBefore.IsZero() {
		query = query.Where("create_time < ?", latestBefore)
	}

	if err := query.Limit(limit).Find(&videos).Error; err != nil {
		return nil, fmt.Errorf("list following videos: %w", err)
	}
	return videos, nil
}

func (repo *FeedRepo) ListLikesCountWithCursor(
	ctx context.Context,
	limit int,
	cursor *LikesCountCursor,
) ([]*video.Video, error) {
	videos := make([]*video.Video, 0, limit)

	query := repo.db.WithContext(ctx).
		Model(&video.Video{}).
		Order("likes_count DESC, id DESC")

	if cursor != nil {
		query = query.Where(
			"(likes_count < ?) OR (likes_count = ? AND id < ?)",
			cursor.LikesCount,
			cursor.LikesCount,
			cursor.ID,
		)
	}

	if err := query.Limit(limit).Find(&videos).Error; err != nil {
		return nil, fmt.Errorf("list videos by likes count: %w", err)
	}
	return videos, nil
}
