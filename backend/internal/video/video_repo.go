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

func (repo *VideoRepo) CreateVideo(
	ctx context.Context,
	video *Video,
) error {
	return repo.db.WithContext(ctx).Create(video).Error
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
