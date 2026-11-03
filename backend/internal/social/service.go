package social

import (
	"context"
	"errors"
	"feed-video/internal/account"
	"feed-video/internal/middleware/rabbitmq"
	redis2 "feed-video/internal/middleware/redis"
	"log"

	"gorm.io/gorm"
)

var (
	ErrFollowSelf      = errors.New("can not follow self")
	ErrAlreadyFollow   = errors.New("already followed")
	ErrNotFollowed     = errors.New("not followed")
	ErrVloggerNotFound = errors.New("vlogger not found")
)

type SocialService struct {
	repo        *SocialRepo
	accountRepo *account.AccountRepo
	socialMQ    *rabbitmq.SocialMQ
	cache       *redis2.Client
}

func NewSocialService(
	repo *SocialRepo,
	accountRepo *account.AccountRepo,
	socialMQ *rabbitmq.SocialMQ,
	cache *redis2.Client,
) *SocialService {
	return &SocialService{repo: repo, accountRepo: accountRepo, socialMQ: socialMQ, cache: cache}
}

func (s *SocialService) Follow(ctx context.Context, social *Social) error {
	if _, err := s.accountRepo.FindByID(ctx, social.FollowerID); err != nil {
		return err
	}
	if _, err := s.accountRepo.FindByID(ctx, social.VloggerID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrVloggerNotFound
		}
		return err
	}
	if social.FollowerID == social.VloggerID {
		return ErrFollowSelf
	}
	isFollowed, err := s.repo.IsFollowed(ctx, social)
	if err != nil {
		return err
	}
	if isFollowed {
		return ErrAlreadyFollow
	}
	//先写 DB，再失效缓存，最后发 MQ（通知失败不影响业务）
	if err := s.repo.Follow(ctx, social); err != nil {
		return err
	}
	s.invalidateFollowingFeedCache(context.Background(), social.FollowerID)
	if s.socialMQ != nil {
		if err := s.socialMQ.Follow(ctx, social.FollowerID, social.VloggerID); err != nil {
			log.Printf("social MQ Follow 发布失败: %v", err)
		}
	}
	return nil
}

func (s *SocialService) Unfollow(ctx context.Context, social *Social) error {
	if _, err := s.accountRepo.FindByID(ctx, social.FollowerID); err != nil {
		return err
	}
	if _, err := s.accountRepo.FindByID(ctx, social.VloggerID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrVloggerNotFound
		}
		return err
	}

	isFollowed, err := s.repo.IsFollowed(ctx, social)
	if err != nil {
		return err
	}
	if !isFollowed {
		return ErrNotFollowed
	}

	if err := s.repo.Unfollow(ctx, social); err != nil {
		return err
	}
	s.invalidateFollowingFeedCache(context.Background(), social.FollowerID)
	if s.socialMQ != nil {
		if err := s.socialMQ.UnFollow(ctx, social.FollowerID, social.VloggerID); err != nil {
			log.Printf("social MQ UnFollow 发布失败: %v", err)
		}
	}
	return nil
}

func (s *SocialService) invalidateFollowingFeedCache(ctx context.Context, accountID uint) {
	if s.cache == nil {
		return
	}
	//* 分别代表分页/游标/时间范围等可变部分
	pattern := s.cache.Key("feed:listByFollowing:*:accountID=%d:*", accountID)
	if err := s.cache.DelByPattern(ctx, pattern); err != nil {
		log.Printf("失效 Following 缓存失败: accountID=%d, err=%v", accountID, err)
	}
}

func (s *SocialService) GetAllFollowers(ctx context.Context, vloggerID uint) ([]*account.Account, error) {
	if _, err := s.accountRepo.FindByID(ctx, vloggerID); err != nil {
		return nil, err
	}
	return s.repo.GetAllFollowers(ctx, vloggerID)
}

func (s *SocialService) GetAllVloggers(ctx context.Context, followerID uint) ([]*account.Account, error) {
	if _, err := s.accountRepo.FindByID(ctx, followerID); err != nil {
		return nil, err
	}
	return s.repo.GetAllVloggers(ctx, followerID)
}

func (s *SocialService) CountFollowers(ctx context.Context, vloggerID uint) (int64, error) {
	return s.repo.CountFollowers(ctx, vloggerID)
}

func (s *SocialService) CountVloggers(ctx context.Context, followerID uint) (int64, error) {
	return s.repo.CountVloggers(ctx, followerID)
}
