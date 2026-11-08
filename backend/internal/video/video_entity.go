package video

import "time"

type Video struct {
	ID          uint      `gorm:"primaryKey;index:idx_create_time_id,priority:2" json:"id"`
	AuthorID    uint      `gorm:"index;not null" json:"author_id"`
	Username    string    `gorm:"type:varchar(255);not null" json:"username"`
	Title       string    `gorm:"type:varchar(255);not null" json:"title"`
	Description string    `gorm:"type:varchar(255)" json:"description,omitempty"`
	PlayURL     string    `gorm:"type:varchar(255);not null" json:"play_url"`
	CoverURL    string    `gorm:"type:varchar(255);not null" json:"cover_url"`
	CreateTime  time.Time `gorm:"autoCreateTime;index;index:idx_create_time_id,priority:1" json:"create_time"`
	LikesCount  int64     `gorm:"not null;default:0" json:"likes_count"`
	Popularity  int64     `gorm:"not null;default:0" json:"popularity"`
}

const (
	EventTypeVideoPublished = "video_published"

	OutboxStatusPending   = "pending"
	OutboxStatusPublished = "published"
)

type OutboxMsg struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	VideoID    uint      `gorm:"index;not null" json:"video_id"`
	EventType  string    `gorm:"type:varchar(64);not null" json:"event_type"`
	Status     string    `gorm:"type:varchar(32);not null;index" json:"status"`
	CreateTime time.Time `gorm:"autoCreateTime" json:"create_time"`
}

type PublishVideoRequest struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	PlayURL     string `json:"play_url"`
	CoverURL    string `json:"cover_url"`
}

type ListByAuthorIDRequest struct {
	AuthorID uint `json:"author_id"`
}

type GetVideoDetailRequest struct {
	ID uint `json:"id"`
}
