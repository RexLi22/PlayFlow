package account

import (
	"context"
	"errors"
	"time"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

type AccountRepo struct {
	db *gorm.DB
}

func NewAccountRepo(db *gorm.DB) *AccountRepo {
	return &AccountRepo{db: db}
}

func (repo *AccountRepo) CreateAccount(ctx context.Context, account *Account) error {
	//.WithContext(ctx) 的核心作用是：将当前的 Context（上下文）传递给底层的数据库驱动，从而实现对数据库操作的“生命周期控制”和“超时/取消控制”。
	err := repo.db.WithContext(ctx).Create(account).Error
	if err == nil {
		return nil
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
		return ErrUsernameTaken
	}

	return err
}

// RenameWithToken 在一个事务里改用户名并写入新 token；用户名冲突返回 ErrUsernameTaken。
func (repo *AccountRepo) RenameWithToken(ctx context.Context, id uint, newUsername, token string) error {
	err := repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&Account{}).Where("id = ?", id).Update("username", newUsername)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return tx.Model(&Account{}).Where("id = ?", id).Update("token", token).Error
	})
	if err == nil {
		return nil
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
		return ErrUsernameTaken
	}
	return err
}

func (repo *AccountRepo) FindByUsername(ctx context.Context, username string) (*Account, error) {
	var account Account
	if err := repo.db.WithContext(ctx).First(&account, "username = ?", username).Error; err != nil {
		return nil, err
	}
	return &account, nil
}

func (repo *AccountRepo) Login(
	ctx context.Context, id uint, token, refreshHash string, refreshExpiresAt time.Time,
) error {
	result := repo.db.WithContext(ctx).Model(&Account{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"token":              token,
			"refresh_token_hash": refreshHash,
			"refresh_expires_at": refreshExpiresAt,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (repo *AccountRepo) FindByID(ctx context.Context, id uint) (*Account, error) {
	var account Account
	if err := repo.db.WithContext(ctx).First(&account, id).Error; err != nil {
		return nil, err
	}
	return &account, nil
}

func (repo *AccountRepo) Logout(ctx context.Context, id uint, token string) error {
	result := repo.db.WithContext(ctx).Model(&Account{}).
		Where("id = ? AND CAST(token AS BINARY) = ?", id, token).
		Updates(map[string]interface{}{
			"token":              "",
			"refresh_token_hash": "",
			"refresh_expires_at": nil,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrLoginStateChanged
	}
	return nil
}

func (repo *AccountRepo) FindByRefreshTokenHash(ctx context.Context, hash string) (*Account, error) {
	var account Account
	if err := repo.db.WithContext(ctx).
		Where("refresh_token_hash = ?", hash).First(&account).Error; err != nil {
		return nil, err
	}
	return &account, nil
}

func (repo *AccountRepo) UpdateAccessTokenByRefresh(
	ctx context.Context, id uint, refreshHash, token string,
) error {
	result := repo.db.WithContext(ctx).Model(&Account{}).
		Where("id = ? AND refresh_token_hash = ? AND refresh_expires_at > ?",
			id, refreshHash, time.Now()).
		Update("token", token)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrInvalidRefreshToken
	}
	return nil
}

func (repo *AccountRepo) UpdateAvatar(ctx context.Context, accountID uint, avatarURL string) error {
	return repo.db.WithContext(ctx).
		Model(&Account{}).
		Where("id = ?", accountID).
		Update("avatar_url", avatarURL).Error
}

func (repo *AccountRepo) UpdateFields(ctx context.Context, id uint, updates map[string]interface{}) error {
	return repo.db.WithContext(ctx).
		Model(&Account{}).
		Where("id = ?", id).
		Updates(updates).Error
}

func (repo *AccountRepo) ChangePassword(ctx context.Context, id uint, newPassword string) error {
	return repo.db.WithContext(ctx).
		Model(&Account{}).
		Where("id = ?", id).
		Update("password", newPassword).Error
}
