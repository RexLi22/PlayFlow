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
