package social

import (
	"context"
	"errors"
	"log"
	"playflow/internal/account"
	"playflow/internal/middleware/rabbitmq"
	redis2 "playflow/internal/middleware/redis"

	"gorm.io/gorm"
)

var (
	ErrFollowSelf      = errors.New("can not follow self")
	ErrAlreadyFollow   = errors.New("already followed")
	ErrNotFollowed     = errors.New("not followed")
	ErrCreatorNotFound = errors.New("creator not found")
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
	if _, err := s.accountRepo.FindByID(ctx, social.CreatorID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrCreatorNotFound
		}
		return err
	}
	if social.FollowerID == social.CreatorID {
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
	s.addFollowingCache(context.Background(), social.FollowerID, social.CreatorID)
	if s.socialMQ != nil {
		if err := s.socialMQ.Follow(ctx, social.FollowerID, social.CreatorID); err != nil {
			log.Printf("social MQ Follow 发布失败: %v", err)
		}
	}
	return nil
}

func (s *SocialService) Unfollow(ctx context.Context, social *Social) error {
	if _, err := s.accountRepo.FindByID(ctx, social.FollowerID); err != nil {
		return err
	}
	if _, err := s.accountRepo.FindByID(ctx, social.CreatorID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrCreatorNotFound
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
	s.removeFollowingCache(context.Background(), social.FollowerID, social.CreatorID)
	if s.socialMQ != nil {
		if err := s.socialMQ.UnFollow(ctx, social.FollowerID, social.CreatorID); err != nil {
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

func (s *SocialService) addFollowingCache(ctx context.Context, followerID, creatorID uint) {
	if s.cache == nil {
		return
	}

	key := FollowingKey(s.cache, followerID)
	exists, err := s.cache.Exists(ctx, key)
	if err != nil {
		log.Printf("check following cache failed: follower=%d err=%v", followerID, err)
		return
	}

	if !exists {
		// key 不存在（首次使用/被清空）：从 DB 整体重建，避免只写入本次关注、
		// 丢掉这个用户此前已有的关注。
		ids, err := s.repo.ListFollowingIDs(ctx, followerID)
		if err != nil {
			log.Printf("rebuild following cache failed: follower=%d err=%v", followerID, err)
			return
		}
		if err := s.cache.SAdd(ctx, key, ids...); err != nil {
			log.Printf("rebuild following cache write failed: follower=%d err=%v", followerID, err)
		}
		return
	}

	if err := s.cache.SAdd(ctx, key, creatorID); err != nil {
		log.Printf("add following cache failed: follower=%d creator=%d err=%v", followerID, creatorID, err)
	}
}

func (s *SocialService) removeFollowingCache(ctx context.Context, followerID, creatorID uint) {
	if s.cache == nil {
		return
	}
	if err := s.cache.SRem(ctx, FollowingKey(s.cache, followerID), creatorID); err != nil {
		log.Printf("remove following cache failed: follower=%d creator=%d err=%v", followerID, creatorID, err)
	}
}

func (s *SocialService) GetAllFollowers(ctx context.Context, creatorID uint) ([]*account.Account, error) {
	if _, err := s.accountRepo.FindByID(ctx, creatorID); err != nil {
		return nil, err
	}
	return s.repo.GetAllFollowers(ctx, creatorID)
}

func (s *SocialService) GetAllCreators(ctx context.Context, followerID uint) ([]*account.Account, error) {
	if _, err := s.accountRepo.FindByID(ctx, followerID); err != nil {
		return nil, err
	}
	return s.repo.GetAllCreators(ctx, followerID)
}

func (s *SocialService) CountFollowers(ctx context.Context, creatorID uint) (int64, error) {
	return s.repo.CountFollowers(ctx, creatorID)
}

func (s *SocialService) CountCreators(ctx context.Context, followerID uint) (int64, error) {
	return s.repo.CountCreators(ctx, followerID)
}
