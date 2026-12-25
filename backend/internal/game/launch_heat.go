package game

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	cacheclient "playflow/internal/middleware/redis"
)

const (
	EventLaunch  = "game_launched"
	PlayHeat     = 1
	LikeHeat     = 3
	CommentHeat  = 5
	PlayCooldown = time.Hour
)

// MySQL 保存滚动冷却截止时间，避免 Redis 冷启动、故障或并发请求重复加分。
type GamePlayCooldown struct {
	AccountID uint  `gorm:"primaryKey;autoIncrement:false"`
	GameID    uint  `gorm:"primaryKey;autoIncrement:false"`
	NextMS    int64 `gorm:"not null"`
}

// 签发成功只代表一次启动请求。游客和冷却期内的请求计入启动次数，不贡献热度。
func (p *Player) recordLaunch(ctx context.Context, gameID, accountID uint) error {
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	now := time.Now()
	msg := OutboxMsg{GameID: gameID, EventType: EventLaunch, Status: OutboxStatusPending, CreateTime: now}
	if accountID == 0 {
		return p.DB.WithContext(ctx).Create(&msg).Error
	}
	key := p.Cache.Key("play:heat:cooldown:%d:%d", gameID, accountID)
	if p.Cache != nil {
		quick, stop := context.WithTimeout(ctx, 40*time.Millisecond)
		hit, _ := p.Cache.Exists(quick, key)
		stop()
		if hit {
			return p.DB.WithContext(ctx).Create(&msg).Error
		}
	}
	next := now.Add(PlayCooldown)
	err := p.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row := GamePlayCooldown{GameID: gameID, AccountID: accountID}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
			return err
		}
		res := tx.Model(&row).Where("next_ms <= ?", now.UnixMilli()).UpdateColumn("next_ms", next.UnixMilli())
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 1 {
			msg.HeatDelta = PlayHeat
		}
		return tx.Create(&msg).Error
	})
	if err == nil && msg.HeatDelta > 0 && p.Cache != nil {
		quick, stop := context.WithTimeout(ctx, 40*time.Millisecond)
		defer stop()
		_ = p.Cache.MarkCooldown(quick, key, time.Until(next))
	}
	return err
}

// 消费者可能在提交数据库后、确认消息前重启。用同一事件编号分别保护持久计数和分钟榜。
func ApplyLaunch(ctx context.Context, db *gorm.DB, cache *cacheclient.Client, id uint) error {
	var event OutboxMsg
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("event_type = ?", EventLaunch).First(&event, id).Error; err != nil {
			return err
		}
		if event.AppliedAt != nil {
			return nil
		}
		res := tx.Model(&Game{}).Where("id = ?", event.GameID).UpdateColumns(map[string]any{
			"play_count": gorm.Expr("play_count + 1"),
			"popularity": gorm.Expr("popularity + ?", event.HeatDelta),
		})
		if res.Error != nil {
			return res.Error
		}
		return tx.Model(&event).UpdateColumn("applied_at", time.Now()).Error
	})
	if err != nil || cache == nil {
		return err
	}
	return cache.ApplyLaunchHeat(ctx, event.ID, event.GameID, event.HeatDelta, event.CreateTime)
}
