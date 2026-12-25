package game

import (
	"context"
	"errors"
	"fmt"
	"log"
	"playflow/internal/middleware/rabbitmq"
	redis2 "playflow/internal/middleware/redis"
	"regexp"
	"strings"

	"gorm.io/gorm"
)

var (
	ErrInvalidComment      = errors.New("invalid comment")
	ErrCommentNotFound     = errors.New("comment not found")
	ErrCommentUnauthorized = errors.New("unauthorized")
)

type CommentService struct {
	repo         *CommentRepo
	gameRepo     *GameRepo
	cache        *redis2.Client
	commentMQ    *rabbitmq.CommentMQ
	popularityMQ *rabbitmq.PopularityMQ
}

func NewCommentService(repo *CommentRepo, gameRepo *GameRepo, cache *redis2.Client, commentMQ *rabbitmq.CommentMQ, popularityMQ *rabbitmq.PopularityMQ) *CommentService {
	return &CommentService{repo: repo, gameRepo: gameRepo, cache: cache, commentMQ: commentMQ, popularityMQ: popularityMQ}
}

// Publish 优先把评论投递给 CommentMQ；投递失败才当场写 MySQL。
func (s *CommentService) Publish(ctx context.Context, comment *Comment) error {
	if comment == nil {
		return fmt.Errorf("%w: comment is required", ErrInvalidComment)
	}

	comment.Username = strings.TrimSpace(comment.Username)
	comment.Content = strings.TrimSpace(comment.Content)
	if comment.GameID == 0 || comment.AuthorID == 0 {
		return fmt.Errorf("%w: game_id and author_id are required", ErrInvalidComment)
	}
	if comment.Content == "" {
		return fmt.Errorf("%w: content is required", ErrInvalidComment)
	}

	exists, err := s.gameRepo.IsExist(ctx, comment.GameID)
	if err != nil {
		return fmt.Errorf("check game %d: %w", comment.GameID, err)
	}
	if !exists {
		return ErrGameNotFound
	}

	mysqlEnqueued := false
	if s.commentMQ != nil &&
		s.commentMQ.Publish(ctx, comment.Username, comment.GameID, comment.AuthorID, comment.Content) == nil {
		mysqlEnqueued = true
	}

	redisEnqueued := false
	if s.popularityMQ != nil && s.popularityMQ.Update(ctx, comment.GameID, CommentHeat) == nil {
		redisEnqueued = true
	}

	if mysqlEnqueued && redisEnqueued {
		s.notifyMentions(ctx, comment)
		return nil
	}
	// 评论入队失败：当场同步写 MySQL（事务内再查一次游戏）
	if !mysqlEnqueued {
		if err := s.repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Select("id").First(&Game{}, comment.GameID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrGameNotFound
				}
				return err
			}
			if err := tx.Create(comment).Error; err != nil {
				return fmt.Errorf("create comment: %w", err)
			}
			return tx.Model(&Game{}).Where("id = ?", comment.GameID).
				UpdateColumn("popularity", gorm.Expr("popularity + ?", CommentHeat)).Error
		}); err != nil {
			return err
		}
	}

	if !redisEnqueued {
		UpdatePopularityCache(ctx, s.cache, comment.GameID, CommentHeat)
	}
	s.notifyMentions(ctx, comment)
	return nil
}

func (s *CommentService) GetAll(ctx context.Context, gameID uint) ([]Comment, error) {
	if gameID == 0 {
		return nil, fmt.Errorf("%w: game_id is required", ErrInvalidComment)
	}

	exists, err := s.gameRepo.IsExist(ctx, gameID)
	if err != nil {
		return nil, fmt.Errorf("check game %d: %w", gameID, err)
	}
	if !exists {
		return nil, ErrGameNotFound
	}

	return s.repo.GetAllComments(ctx, gameID)
}

func (s *CommentService) Delete(ctx context.Context, commentID uint, accountID uint) error {
	comment, err := s.repo.GetByID(ctx, commentID)
	if err != nil {
		return fmt.Errorf("load comment %d: %w", commentID, err)
	}
	if comment == nil {
		return ErrCommentNotFound
	}
	if comment.AuthorID != accountID {
		return ErrCommentUnauthorized
	}

	if s.commentMQ != nil && s.commentMQ.Delete(ctx, commentID) == nil {
		return nil
	}

	return s.repo.DeleteComment(ctx, comment)
}

var mentionRegex = regexp.MustCompile(`@(\w+)`)

func (s *CommentService) notifyMentions(ctx context.Context, comment *Comment) {
	matches := mentionRegex.FindAllStringSubmatch(comment.Content, -1) //参数-1表示不限制匹配数量
	if len(matches) == 0 {
		return
	}

	//seen 去重：@bob @bob 只生成一条
	seen := make(map[string]bool)
	for _, m := range matches {
		username := m[1]
		if seen[username] || username == comment.Username {
			continue
		}
		seen[username] = true

		var recipientID uint
		if err := s.repo.db.WithContext(ctx).Table("accounts").
			Where("username = ?", username).
			Select("id").
			Scan(&recipientID).Error; err != nil || recipientID == 0 {
			continue
		}

		notification := &Notification{
			RecipientID: recipientID,
			SenderID:    comment.AuthorID,
			Type:        "mention",
			TargetID:    comment.GameID,
			Content:     comment.Username + " 在评论中提到了你",
		}
		if err := s.repo.db.WithContext(ctx).Create(notification).Error; err != nil {
			log.Printf("create mention notification failed: %v", err)
		}
	}
}
