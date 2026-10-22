package account

import (
	"context"
	"errors"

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

func (repo *AccountRepo) FindByUsername(ctx context.Context, username string) (*Account, error) {
	var account Account
	if err := repo.db.WithContext(ctx).First(&account, "username = ?", username).Error; err != nil {
		return nil, err
	}
	return &account, nil
}

func (repo *AccountRepo) Login(ctx context.Context, id uint, token string) error {
	result := repo.db.WithContext(ctx).Model(&Account{}).Where("id=?", id).Update("token", token)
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
	result := repo.db.WithContext(ctx).Model(&Account{}).Where("id= ? AND CAST(token AS BINARY) = ?", id, token).Update("token", "")
	if result.Error != nil {
		return result.Error
	}
	//操作执行了，但没有匹配到当前登录状态，例如 Token 已被替换
	if result.RowsAffected == 0 {
		return ErrLoginStateChanged
	}
	return nil
}
