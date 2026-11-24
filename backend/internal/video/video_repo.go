package video

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
)

var ErrVideoNotFound = errors.New("video not found")

type VideoRepo struct {
	db *gorm.DB
}

func NewVideoRepo(db *gorm.DB) *VideoRepo {
	return &VideoRepo{db: db}
}

func (repo *VideoRepo) GetVideoByID(
	ctx context.Context,
	id uint,
) (*Video, error) {
	var video Video
	if err := repo.db.WithContext(ctx).First(&video, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrVideoNotFound
		}
		return nil, fmt.Errorf("query video %d: %w", id, err)
	}
	return &video, nil
}

func (repo *VideoRepo) ListByAuthorID(ctx context.Context, authorID uint) ([]Video, error) {
	var videos []Video
	if err := repo.db.WithContext(ctx).
		Where("author_id = ?", authorID).
		Order("create_time desc").
		Limit(200).
		Find(&videos).Error; err != nil {
		return nil, err
	}
	return videos, nil
}

func (repo *VideoRepo) IsExist(ctx context.Context, id uint) (bool, error) {
	var video Video
	if err := repo.db.WithContext(ctx).First(&video, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (repo *VideoRepo) ChangePopularity(ctx context.Context, id uint, change int64) error {
	if err := repo.db.WithContext(ctx).Model(&Video{}).
		Where("id = ?", id).
		UpdateColumn("popularity", gorm.Expr("GREATEST(popularity + ?, 0)", change)).Error; err != nil {
		return err
	}
	return nil
}

func (repo *VideoRepo) CreateVideoWithOutbox(
	ctx context.Context,
	video *Video,
	eventType string,
) (*OutboxMsg, error) {
	var msg OutboxMsg
	//.Transaction(func(tx *gorm.DB) error { ... })是 GORM 提供的事务封装方法
	//返回nil自动commit，返回error自动rollback
	err := repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(video).Error; err != nil {
			return fmt.Errorf("create video: %w", err)
		}

		msg = OutboxMsg{
			VideoID:   video.ID,
			EventType: eventType,
			Status:    OutboxStatusPending,
		}
		if err := tx.Create(&msg).Error; err != nil {
			return fmt.Errorf("create outbox message: %w", err)
		}

		tags := ExtractTags(video.Title + " " + video.Description)
		for _, tagName := range tags {
			var tag Tag
			if err := tx.Where("name = ?", tagName).
				FirstOrCreate(&tag, Tag{Name: tagName}).Error; err != nil {
				return fmt.Errorf("find or create tag %q: %w", tagName, err)
			}
			if err := tx.Create(&VideoTag{
				VideoID: video.ID,
				TagID:   tag.ID,
			}).Error; err != nil {
				return fmt.Errorf("create video tag %q: %w", tagName, err)
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return &msg, nil
}

func (repo *VideoRepo) CountByAuthor(ctx context.Context, authorID uint) (int64, error) {
	var count int64
	if err := repo.db.WithContext(ctx).
		Model(&Video{}).
		Where("author_id = ?", authorID).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (repo *VideoRepo) TotalLikesByAuthor(ctx context.Context, authorID uint) (int64, error) {
	var total int64
	if err := repo.db.WithContext(ctx).
		Model(&Video{}).
		Where("author_id = ?", authorID).
		Select("COALESCE(SUM(likes_count), 0)").
		Scan(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

func (repo *VideoRepo) ListRecentByAuthor(ctx context.Context, authorID uint, limit int) ([]Video, error) {
	videos := make([]Video, 0, limit)
	if err := repo.db.WithContext(ctx).
		Where("author_id = ?", authorID).
		Order("create_time DESC, id DESC").
		Limit(limit).
		Find(&videos).Error; err != nil {
		return nil, err
	}
	return videos, nil
}

func (repo *VideoRepo) ListAuthorIDs(ctx context.Context) ([]uint, error) {
	ids := make([]uint, 0)
	if err := repo.db.WithContext(ctx).
		Model(&Video{}).
		Distinct("author_id").
		Pluck("author_id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}
