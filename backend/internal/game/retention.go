package game

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

const (
	versionLimit        = 5
	retiring            = "RETIRING"
	EventVersionRetired = "version_retired"
)

// 在更新版本的事务内执行。当前版本占一个名额，其余按版本号从新到旧保留。
func retireOldVersions(tx *gorm.DB, gameID, currentID uint) error {
	var ids []uint
	if err := tx.Model(&GameVersion{}).
		Where("game_id = ? AND status = ? AND id <> ?", gameID, Published, currentID).
		Order("version DESC").Pluck("id", &ids).Error; err != nil {
		return err
	}
	if len(ids) < versionLimit {
		return nil
	}
	expired := ids[versionLimit-1:]
	if err := tx.Model(&GameVersion{}).Where("id IN ?", expired).Update("status", retiring).Error; err != nil {
		return err
	}
	jobs := make([]OutboxMsg, 0, len(expired))
	for _, id := range expired {
		jobs = append(jobs, OutboxMsg{GameID: gameID, PackageID: id, EventType: EventVersionRetired, Status: OutboxStatusPending})
	}
	return tx.CreateInBatches(jobs, 100).Error
}

// 待清理版本不能再被选为回滚目标。先删对象再删记录，失败后重投仍能找到原路径。
func (p *Packages) CleanupVersion(ctx context.Context, gameID, versionID uint) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	db := p.DB.WithContext(ctx)
	var v GameVersion
	err := db.Joins("JOIN games ON games.id = game_versions.game_id AND games.current_version_id <> game_versions.id").
		Where("game_versions.id = ? AND game_versions.game_id = ? AND game_versions.status = ?", versionID, gameID, retiring).
		Take(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := p.Store.RemoveRelease(ctx, v.AuthorID, v.ResourcePrefix, v.PackageKey); err != nil {
		return err
	}
	return db.Where("status = ?", retiring).Delete(&v).Error
}
