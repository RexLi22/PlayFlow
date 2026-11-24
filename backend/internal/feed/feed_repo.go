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
	latestID uint,
) ([]*video.Video, error) {
	videos := make([]*video.Video, 0, limit)

	query := repo.db.WithContext(ctx).
		Model(&video.Video{}).
		Order("create_time DESC, id DESC")

	if viewerAccountID > 0 {
		followingSubQuery := repo.db.WithContext(ctx).
			Model(&social.Social{}).
			Select("vlogger_id").
			Where("follower_id = ?", viewerAccountID)
		query = query.Where("author_id IN (?)", followingSubQuery)
	}

	if !latestBefore.IsZero() {
		if latestID > 0 {
			// 秒级游标：同一秒内用 id 继续往后翻
			nextSecond := latestBefore.Add(time.Second)
			query = query.Where(
				"create_time < ? OR (create_time >= ? AND create_time < ? AND id < ?)",
				latestBefore, latestBefore, nextSecond, latestID,
			)
		} else {
			query = query.Where("create_time < ?", latestBefore)
		}
	}

	if err := query.Limit(limit).Find(&videos).Error; err != nil {
		return nil, fmt.Errorf("list following videos: %w", err)
	}
	return videos, nil
}

func (repo *FeedRepo) ListFollowingIDs(ctx context.Context, followerID uint) ([]uint, error) {
	ids := make([]uint, 0)
	if err := repo.db.WithContext(ctx).
		Model(&social.Social{}).
		Where("follower_id = ?", followerID).
		Pluck("vlogger_id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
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

func (repo *FeedRepo) ListByPopularity(
	ctx context.Context,
	limit int,
	popularityBefore int64,
	timeBefore time.Time,
	idBefore uint,
) ([]*video.Video, error) {
	videos := make([]*video.Video, 0, limit)

	query := repo.db.WithContext(ctx).
		Model(&video.Video{}).
		Order("popularity DESC, create_time DESC, id DESC")

	// 只有游标完整时才加过滤（popularity 允许为 0，所以不能用零值判断）
	if !timeBefore.IsZero() && idBefore > 0 {
		query = query.Where(
			"(popularity < ?) OR (popularity = ? AND create_time < ?) OR (popularity = ? AND create_time = ? AND id < ?)",
			popularityBefore,
			popularityBefore, timeBefore,
			popularityBefore, timeBefore, idBefore,
		)
	}

	if err := query.Limit(limit).Find(&videos).Error; err != nil {
		return nil, fmt.Errorf("list videos by popularity: %w", err)
	}
	return videos, nil
}

func (repo *FeedRepo) ListByTag(
	ctx context.Context,
	tagName string,
	limit int,
) ([]*video.Video, error) {
	videos := make([]*video.Video, 0, limit)

	err := repo.db.WithContext(ctx).
		Model(&video.Video{}).
		Table("videos").
		Joins("JOIN video_tags ON video_tags.video_id = videos.id").
		Joins("JOIN tags ON tags.id = video_tags.tag_id").
		Where("tags.name = ?", tagName).
		Order("videos.create_time desc").
		Limit(limit).
		Find(&videos).Error
	if err != nil {
		return nil, fmt.Errorf("list videos by tag: %w", err)
	}
	return videos, nil
}
