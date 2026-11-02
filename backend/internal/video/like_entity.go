package video

import "time"

// Like 是一条"账号-视频"的点赞关系；(account_id, video_id) 唯一。
type Like struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	AccountID uint      `gorm:"uniqueIndex:uk_like_account_video,priority:1;not null" json:"account_id"`
	VideoID   uint      `gorm:"uniqueIndex:uk_like_account_video,priority:2;not null" json:"video_id"`
	CreatedAt time.Time `gorm:"autoCreateTime" json:"created_at"`
}

type LikeRequest struct {
	VideoID uint `json:"video_id"`
}

type LikeResponse struct {
	Liked  bool `json:"liked"`
	Queued bool `json:"queued"`
}
