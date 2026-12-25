package game

import "time"

// Like 是一条"账号-游戏"的点赞关系；(account_id, game_id) 唯一。
type Like struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	AccountID uint      `gorm:"uniqueIndex:uk_like_account_game,priority:1;not null" json:"account_id"`
	GameID    uint      `gorm:"uniqueIndex:uk_like_account_game,priority:2;not null" json:"game_id"`
	CreatedAt time.Time `gorm:"autoCreateTime" json:"created_at"`
}

type LikeRequest struct {
	GameID uint `json:"game_id"`
}

type LikeResponse struct {
	Liked  bool `json:"liked"`
	Queued bool `json:"queued"`
}
