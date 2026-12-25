package social

import (
	"context"
	"playflow/internal/account"

	"gorm.io/gorm"
)

type SocialRepo struct {
	db *gorm.DB
}

func NewSocialRepo(db *gorm.DB) *SocialRepo {
	return &SocialRepo{db: db}
}

func (r *SocialRepo) Follow(ctx context.Context, social *Social) error {
	return r.db.WithContext(ctx).Create(social).Error
}

func (r *SocialRepo) Unfollow(ctx context.Context, social *Social) error {
	return r.db.WithContext(ctx).
		Where("follower_id = ? AND creator_id = ?", social.FollowerID, social.CreatorID).
		Delete(&Social{}).Error
}

func (r *SocialRepo) IsFollowed(ctx context.Context, social *Social) (bool, error) {
	var count int64
	if err := r.db.WithContext(ctx).
		Model(&Social{}).
		Where("follower_id = ? AND creator_id = ?", social.FollowerID, social.CreatorID).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *SocialRepo) GetAllFollowers(ctx context.Context, creatorID uint) ([]*account.Account, error) {
	var relations []Social
	if err := r.db.WithContext(ctx).
		Model(&Social{}).
		Where("creator_id = ?", creatorID).
		Limit(200).
		Find(&relations).Error; err != nil {
		return nil, err
	}

	followerIDs := make([]uint, 0, len(relations))
	for _, rel := range relations {
		followerIDs = append(followerIDs, rel.FollowerID)
	}
	if len(followerIDs) == 0 {
		return []*account.Account{}, nil
	}

	var followers []*account.Account
	if err := r.db.WithContext(ctx).
		Model(&account.Account{}).
		Where("id IN ?", followerIDs).
		Find(&followers).Error; err != nil {
		return nil, err
	}
	return followers, nil
}

func (r *SocialRepo) GetAllCreators(ctx context.Context, followerID uint) ([]*account.Account, error) {
	var relations []Social
	if err := r.db.WithContext(ctx).
		Model(&Social{}).
		Where("follower_id = ?", followerID).
		Limit(200).
		Find(&relations).Error; err != nil {
		return nil, err
	}

	creatorIDs := make([]uint, 0, len(relations))
	for _, rel := range relations {
		creatorIDs = append(creatorIDs, rel.CreatorID)
	}
	if len(creatorIDs) == 0 {
		return []*account.Account{}, nil
	}

	var creators []*account.Account
	if err := r.db.WithContext(ctx).
		Model(&account.Account{}).
		Where("id IN ?", creatorIDs).
		Find(&creators).Error; err != nil {
		return nil, err
	}
	return creators, nil
}

func (r *SocialRepo) CountFollowers(ctx context.Context, creatorID uint) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).
		Model(&Social{}).
		Where("creator_id = ?", creatorID).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (r *SocialRepo) CountCreators(ctx context.Context, followerID uint) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).
		Model(&Social{}).
		Where("follower_id = ?", followerID).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (r *SocialRepo) ListFollowerIDs(ctx context.Context, creatorID uint) ([]uint, error) {
	ids := make([]uint, 0)
	if err := r.db.WithContext(ctx).
		Model(&Social{}).
		Where("creator_id = ?", creatorID).
		Pluck("follower_id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

func (r *SocialRepo) ListFollowingIDs(ctx context.Context, followerID uint) ([]uint, error) {
	ids := make([]uint, 0)
	if err := r.db.WithContext(ctx).
		Model(&Social{}).
		Where("follower_id = ?", followerID).
		Pluck("creator_id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

// ListFollowerAccountIDs 只用于一次性迁移：所有出现过关注关系的 follower。
func (r *SocialRepo) ListFollowerAccountIDs(ctx context.Context) ([]uint, error) {
	ids := make([]uint, 0)
	if err := r.db.WithContext(ctx).
		Model(&Social{}).
		Distinct("follower_id").
		Pluck("follower_id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}
