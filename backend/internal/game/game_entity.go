package game

import "time"

type Game struct {
	PlayCount   int64  `gorm:"not null;default:0" json:"play_count"`
	ID          uint   `gorm:"primaryKey;index:idx_create_time_id,priority:2" json:"id"`
	AuthorID    uint   `gorm:"index;not null" json:"author_id"`
	Username    string `gorm:"type:varchar(255);not null" json:"username"`
	Title       string `gorm:"type:varchar(255);not null" json:"title"`
	Description string `gorm:"type:varchar(255)" json:"description,omitempty"`
	// 兼容原库的非空字段，旧地址不参与发布、启动或接口返回。
	LegacyURL        string    `gorm:"column:game_url;type:varchar(255);not null;default:''" json:"-"`
	CurrentVersionID *uint     `gorm:"index" json:"current_version_id,omitempty"`
	Status           string    `gorm:"size:16;not null;default:LEGACY" json:"status"`
	CoverURL         string    `gorm:"type:varchar(255);not null" json:"cover_url"`
	CreateTime       time.Time `gorm:"autoCreateTime;index;index:idx_create_time_id,priority:1" json:"create_time"`
	LikesCount       int64     `gorm:"not null;default:0" json:"likes_count"`
	Popularity       int64     `gorm:"not null;default:0" json:"popularity"`
}

const (
	EventTypeGamePublished = "game_published"

	OutboxStatusPending   = "pending"
	OutboxStatusPublished = "published"
)

type OutboxMsg struct {
	AppliedAt  *time.Time `json:"-"`
	HeatDelta  int64      `gorm:"not null;default:0" json:"heat_delta,omitempty"`
	PackageID  uint       `gorm:"not null;default:0" json:"package_id,omitempty"`
	ID         uint       `gorm:"primaryKey" json:"id"`
	GameID     uint       `gorm:"index;not null" json:"game_id"`
	EventType  string     `gorm:"type:varchar(64);not null" json:"event_type"`
	Status     string     `gorm:"type:varchar(32);not null;index" json:"status"`
	CreateTime time.Time  `gorm:"autoCreateTime" json:"create_time"`
}

type PublishGameRequest struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	PackageID   uint   `json:"package_id" binding:"required"`
	CoverURL    string `json:"cover_url"`
}

type ListByAuthorIDRequest struct {
	AuthorID uint `json:"author_id"`
}

type GetGameDetailRequest struct {
	ID uint `json:"id"`
}

type versionInfo struct {
	VersionID uint      `json:"version_id"`
	Version   uint      `json:"version"`
	FileSize  int64     `json:"file_size"`
	CreatedAt time.Time `json:"created_at"`
	IsCurrent bool      `json:"is_current"`
}
