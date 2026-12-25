package social

import "playflow/internal/account"

type Social struct {
	ID         uint `gorm:"primaryKey"`
	FollowerID uint `gorm:"not null;index:idx_social_follower;uniqueIndex:idx_social_follower_creator"`
	CreatorID  uint `gorm:"not null;index:idx_social_creator;uniqueIndex:idx_social_follower_creator"`
}

type FollowRequest struct {
	CreatorID uint `json:"creator_id"`
}

type UnfollowRequest struct {
	CreatorID uint `json:"creator_id"`
}

type GetAllFollowersRequest struct {
	CreatorID uint `json:"creator_id"`
}

type GetAllFollowersResponse struct {
	Followers     []*account.Account `json:"followers"`
	FollowerCount int64              `json:"follower_count"`
}

type GetAllCreatorsRequest struct {
	FollowerID uint `json:"follower_id"`
}

type GetAllCreatorsResponse struct {
	Creators     []*account.Account `json:"creators"`
	CreatorCount int64              `json:"creator_count"`
}

type SocialCounts struct {
	FollowerCount int64 `json:"follower_count"`
	CreatorCount  int64 `json:"creator_count"`
}
