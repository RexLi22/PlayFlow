package video

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

type LikeRepo struct {
	db *gorm.DB
}

func NewLikeRepo(db *gorm.DB) *LikeRepo {
	return &LikeRepo{db: db}
}

// isDupKey 判断是不是唯一索引冲突（MySQL 1062）。
func isDupKey(err error) bool {
	var mysqlErr *mysql.MySQLError
	return errors.As(err, &mysqlErr) && mysqlErr.Number == 1062
}

// LikeVideo 在同一个事务里写关系与计数；重复点赞不报错，返回 changed=false。
func (repo *LikeRepo) LikeVideo(ctx context.Context, accountID, videoID uint) (changed bool, err error) {
	err = repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		like := Like{AccountID: accountID, VideoID: videoID}
		if createErr := tx.Create(&like).Error; createErr != nil {
			if isDupKey(createErr) {
				// 已经赞过：语句失败但事务可以继续，直接提交"什么都没改"
				return nil
			}
			return fmt.Errorf("create like: %w", createErr)
		}
		changed = true

		return tx.Model(&Video{}).Where("id = ?", videoID).
			UpdateColumns(map[string]any{
				"likes_count": gorm.Expr("likes_count + 1"),
				"popularity":  gorm.Expr("popularity + 1"),
			}).Error
	})
	if err != nil {
		return false, err
	}
	return changed, nil
}

// UnlikeVideo 删除关系并减计数；本来没赞过返回 changed=false。
func (repo *LikeRepo) UnlikeVideo(ctx context.Context, accountID, videoID uint) (changed bool, err error) {
	err = repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Where("account_id = ? AND video_id = ?", accountID, videoID).Delete(&Like{})
		if result.Error != nil {
			return fmt.Errorf("delete like: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return nil
		}
		changed = true

		return tx.Model(&Video{}).Where("id = ?", videoID).
			UpdateColumns(map[string]any{
				"likes_count": gorm.Expr("GREATEST(likes_count - 1, 0)"),
				"popularity":  gorm.Expr("GREATEST(popularity - 1, 0)"),
			}).Error
	})
	if err != nil {
		return false, err
	}
	return changed, nil
}

// LikesCount 读回当前点赞数，供响应使用。
func (repo *LikeRepo) LikesCount(ctx context.Context, videoID uint) (int64, error) {
	var current Video
	if err := repo.db.WithContext(ctx).Select("likes_count").First(&current, videoID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, ErrVideoNotFound
		}
		return 0, fmt.Errorf("load likes count: %w", err)
	}
	return current.LikesCount, nil
}

// IsLiked 查询单条"账号-视频"关系是否存在。
func (repo *LikeRepo) IsLiked(ctx context.Context, accountID, videoID uint) (bool, error) {
	var count int64
	if err := repo.db.WithContext(ctx).Model(&Like{}).
		Where("account_id = ? AND video_id = ?", accountID, videoID).
		Count(&count).Error; err != nil {
		return false, fmt.Errorf("count like: %w", err)
	}
	return count > 0, nil
}

// BatchLiked 批量查询"这些视频里哪些被该账号赞过"，一次 IN 查询，避免 N+1。
func (repo *LikeRepo) BatchLiked(ctx context.Context, accountID uint, videoIDs []uint) (map[uint]bool, error) {
	liked := make(map[uint]bool, len(videoIDs))
	if accountID == 0 || len(videoIDs) == 0 {
		return liked, nil
	}

	var likes []Like
	if err := repo.db.WithContext(ctx).Model(&Like{}).
		Where("account_id = ? AND video_id IN ?", accountID, videoIDs).
		Find(&likes).Error; err != nil {
		return nil, fmt.Errorf("list likes: %w", err)
	}
	for _, like := range likes {
		liked[like.VideoID] = true
	}
	return liked, nil
}
