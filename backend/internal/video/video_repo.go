package video

import (
	"context"

	"gorm.io/gorm"
)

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
