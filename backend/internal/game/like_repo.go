package game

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

// LikeGame 在同一个事务里写关系与计数；重复点赞不报错，返回 changed=false。
func (repo *LikeRepo) LikeGame(ctx context.Context, accountID, gameID uint) (changed bool, err error) {
	err = repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		like := Like{AccountID: accountID, GameID: gameID}
		if createErr := tx.Create(&like).Error; createErr != nil {
			if isDupKey(createErr) {
				// 已经赞过：语句失败但事务可以继续，直接提交"什么都没改"
				return nil
			}
			return fmt.Errorf("create like: %w", createErr)
		}
		changed = true

		return tx.Model(&Game{}).Where("id = ?", gameID).
			UpdateColumns(map[string]any{
				"likes_count": gorm.Expr("likes_count + 1"),
				"popularity":  gorm.Expr("popularity + ?", LikeHeat),
			}).Error
	})
	if err != nil {
		return false, err
	}
	return changed, nil
}

// UnlikeGame 删除关系并减计数；本来没赞过返回 changed=false。
func (repo *LikeRepo) UnlikeGame(ctx context.Context, accountID, gameID uint) (changed bool, err error) {
	err = repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Where("account_id = ? AND game_id = ?", accountID, gameID).Delete(&Like{})
		if result.Error != nil {
			return fmt.Errorf("delete like: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return nil
		}
		changed = true

		return tx.Model(&Game{}).Where("id = ?", gameID).
			UpdateColumns(map[string]any{
				"likes_count": gorm.Expr("GREATEST(likes_count - 1, 0)"),
				"popularity":  gorm.Expr("GREATEST(popularity - ?, 0)", LikeHeat),
			}).Error
	})
	if err != nil {
		return false, err
	}
	return changed, nil
}

// LikesCount 读回当前点赞数，供响应使用。
func (repo *LikeRepo) LikesCount(ctx context.Context, gameID uint) (int64, error) {
	var current Game
	if err := repo.db.WithContext(ctx).Select("likes_count").First(&current, gameID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, ErrGameNotFound
		}
		return 0, fmt.Errorf("load likes count: %w", err)
	}
	return current.LikesCount, nil
}

// IsLiked 查询单条"账号-游戏"关系是否存在。
func (repo *LikeRepo) IsLiked(ctx context.Context, accountID, gameID uint) (bool, error) {
	var count int64
	if err := repo.db.WithContext(ctx).Model(&Like{}).
		Where("account_id = ? AND game_id = ?", accountID, gameID).
		Count(&count).Error; err != nil {
		return false, fmt.Errorf("count like: %w", err)
	}
	return count > 0, nil
}

// ListLikedGames 返回该账号点赞过的游戏，按点赞时间倒序，最多 200 条。
func (repo *LikeRepo) ListLikedGames(ctx context.Context, accountID uint) ([]Game, error) {
	var games []Game
	if accountID == 0 {
		return games, nil
	}
	if err := repo.db.WithContext(ctx).
		Model(&Game{}).
		Select("games.*").
		Joins("JOIN likes ON likes.game_id = games.id").
		Where("likes.account_id = ?", accountID).
		Order("likes.created_at desc").
		Limit(200).
		Find(&games).Error; err != nil {
		return nil, err
	}
	return games, nil
}

// BatchLiked 批量查询"这些游戏里哪些被该账号赞过"，一次 IN 查询，避免 N+1。
func (repo *LikeRepo) BatchLiked(ctx context.Context, accountID uint, gameIDs []uint) (map[uint]bool, error) {
	liked := make(map[uint]bool, len(gameIDs))
	if accountID == 0 || len(gameIDs) == 0 {
		return liked, nil
	}

	var likes []Like
	if err := repo.db.WithContext(ctx).Model(&Like{}).
		Where("account_id = ? AND game_id IN ?", accountID, gameIDs).
		Find(&likes).Error; err != nil {
		return nil, fmt.Errorf("list likes: %w", err)
	}
	for _, like := range likes {
		liked[like.GameID] = true
	}
	return liked, nil
}
