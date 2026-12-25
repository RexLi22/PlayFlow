package db

import (
	"fmt"
	"playflow/internal/account"
	"playflow/internal/config"
	"playflow/internal/game"
	"playflow/internal/message"
	"playflow/internal/social"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func NewDB(cfg config.DatabaseConfig) (*gorm.DB, error) {
	dsn := fmt.Sprintf(
		"%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=True&loc=Local&timeout=3s&readTimeout=3s&writeTimeout=3s",
		cfg.User, cfg.Password, cfg.Host, cfg.Port, cfg.DBName,
	)
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}
	return db, nil
}

// ConfigureAPIPool 只调整 API 的连接池，让并发高峰后归还的连接都能被复用。
func ConfigureAPIPool(database *gorm.DB) error {
	pool, err := database.DB()
	if err != nil {
		return err
	}
	const maxConnections = 32
	pool.SetMaxOpenConns(maxConnections)
	pool.SetMaxIdleConns(maxConnections)
	return nil
}

func CloseDB(db *gorm.DB) error {
	//对象：sqlDB。用途：底层连接池，可执行 Ping、Close 等操作
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

func AutoMigrate(db *gorm.DB) error {
	return db.AutoMigrate(&account.Account{}, &game.Game{}, &game.GameVersion{}, &game.GamePlayCooldown{}, &game.OutboxMsg{},
		&game.Like{}, &game.Comment{}, &game.Notification{}, &social.Social{},
		&game.GameTag{}, &game.Tag{}, &message.Message{})
}
