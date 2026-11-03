package video

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

type CommentRepo struct {
	db *gorm.DB
}

func NewCommentRepo(db *gorm.DB) *CommentRepo {
	return &CommentRepo{db: db}
}

func (repo *CommentRepo) CreateComment(ctx context.Context, comment *Comment) error {
	return repo.db.WithContext(ctx).Create(comment).Error
}

func (repo *CommentRepo) GetAllComments(ctx context.Context, videoID uint) ([]Comment, error) {
	var comments []Comment
	err := repo.db.WithContext(ctx).
		Where("video_id = ?", videoID).
		Order("created_at asc").
		Limit(200).
		Find(&comments).Error
	return comments, err
}

func (repo *CommentRepo) GetByID(ctx context.Context, id uint) (*Comment, error) {
	var comment Comment
	if err := repo.db.WithContext(ctx).First(&comment, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &comment, nil
}

func (repo *CommentRepo) DeleteComment(ctx context.Context, comment *Comment) error {
	return repo.db.WithContext(ctx).Delete(comment).Error
}
