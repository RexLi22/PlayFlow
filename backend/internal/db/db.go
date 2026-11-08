package db

import (
	"feed-video/internal/account"
	"feed-video/internal/config"
	"feed-video/internal/message"
	"feed-video/internal/social"
	"feed-video/internal/video"
	"fmt"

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

func CloseDB(db *gorm.DB) error {
	//对象：sqlDB。用途：底层连接池，可执行 Ping、Close 等操作
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

func AutoMigrate(db *gorm.DB) error {
	return db.AutoMigrate(&account.Account{}, &video.Video{}, &video.OutboxMsg{},
		&video.Like{}, &video.Comment{}, &video.Notification{}, &social.Social{},
		&video.VideoTag{}, &video.Tag{}, &message.Message{})
}
