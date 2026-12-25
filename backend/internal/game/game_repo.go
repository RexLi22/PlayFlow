package game

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrGameNotFound = errors.New("game not found")

type GameRepo struct {
	db *gorm.DB
}

func NewGameRepo(db *gorm.DB) *GameRepo {
	return &GameRepo{db: db}
}

func (repo *GameRepo) GetGameByID(
	ctx context.Context,
	id uint,
) (*Game, error) {
	var game Game
	if err := repo.db.WithContext(ctx).First(&game, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrGameNotFound
		}
		return nil, fmt.Errorf("query game %d: %w", id, err)
	}
	return &game, nil
}

func (repo *GameRepo) ListByAuthorID(ctx context.Context, authorID uint) ([]Game, error) {
	var games []Game
	if err := repo.db.WithContext(ctx).
		Where("author_id = ?", authorID).
		Order("create_time desc").
		Limit(200).
		Find(&games).Error; err != nil {
		return nil, err
	}
	return games, nil
}

func (repo *GameRepo) IsExist(ctx context.Context, id uint) (bool, error) {
	var game Game
	if err := repo.db.WithContext(ctx).First(&game, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (repo *GameRepo) ChangePopularity(ctx context.Context, id uint, change int64) error {
	if err := repo.db.WithContext(ctx).Model(&Game{}).
		Where("id = ?", id).
		UpdateColumn("popularity", gorm.Expr("GREATEST(popularity + ?, 0)", change)).Error; err != nil {
		return err
	}
	return nil
}

var (
	ErrPackageNotFound = errors.New("package not found")
	ErrPackageNotReady = errors.New("package is not ready")
	errCurrentVersion  = errors.New("version is already current")
)

func (repo *GameRepo) CreateGameWithOutbox(
	ctx context.Context,
	game *Game,
	packageID uint,
) (*OutboxMsg, error) {
	var msg OutboxMsg
	//.Transaction(func(tx *gorm.DB) error { ... })是 GORM 提供的事务封装方法
	//返回nil自动commit，返回error自动rollback
	err := repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 锁住版本记录，让并发发布只能有一个请求创建游戏及发布事件。
		var version GameVersion
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND author_id = ?", packageID, game.AuthorID).First(&version).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrPackageNotFound
		}
		if err != nil {
			return err
		}
		if version.Status != Ready || version.GameID != nil || version.EntryKey == "" {
			return ErrPackageNotReady
		}
		game.CurrentVersionID = &version.ID
		game.Status = Published
		if err := tx.Create(game).Error; err != nil {
			return fmt.Errorf("create game: %w", err)
		}

		if err := tx.Model(&version).Updates(map[string]any{"game_id": game.ID, "version": 1, "status": Published}).Error; err != nil {
			return err
		}
		msg = OutboxMsg{
			GameID:    game.ID,
			EventType: EventTypeGamePublished,
			Status:    OutboxStatusPending,
		}
		if err := tx.Create(&msg).Error; err != nil {
			return fmt.Errorf("create outbox message: %w", err)
		}

		tags := ExtractTags(game.Title + " " + game.Description)
		for _, tagName := range tags {
			var tag Tag
			if err := tx.Where("name = ?", tagName).
				FirstOrCreate(&tag, Tag{Name: tagName}).Error; err != nil {
				return fmt.Errorf("find or create tag %q: %w", tagName, err)
			}
			if err := tx.Create(&GameTag{
				GameID: game.ID,
				TagID:  tag.ID,
			}).Error; err != nil {
				return fmt.Errorf("create game tag %q: %w", tagName, err)
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return &msg, nil
}

func (repo *GameRepo) CountByAuthor(ctx context.Context, authorID uint) (int64, error) {
	var count int64
	if err := repo.db.WithContext(ctx).
		Model(&Game{}).
		Where("author_id = ?", authorID).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (repo *GameRepo) TotalLikesByAuthor(ctx context.Context, authorID uint) (int64, error) {
	var total int64
	if err := repo.db.WithContext(ctx).
		Model(&Game{}).
		Where("author_id = ?", authorID).
		Select("COALESCE(SUM(likes_count), 0)").
		Scan(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

func (repo *GameRepo) ListRecentByAuthor(ctx context.Context, authorID uint, limit int) ([]Game, error) {
	games := make([]Game, 0, limit)
	if err := repo.db.WithContext(ctx).
		Where("author_id = ?", authorID).
		Order("create_time DESC, id DESC").
		Limit(limit).
		Find(&games).Error; err != nil {
		return nil, err
	}
	return games, nil
}

func (repo *GameRepo) ListAuthorIDs(ctx context.Context) ([]uint, error) {
	ids := make([]uint, 0)
	if err := repo.db.WithContext(ctx).
		Model(&Game{}).
		Distinct("author_id").
		Pluck("author_id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

// 一次查询同时读取版本列表和当前指针，避免切换时两次读取的结果不一致。
func (repo *GameRepo) listVersions(ctx context.Context, authorID, gameID uint) ([]versionInfo, error) {
	var rows []versionInfo
	err := repo.db.WithContext(ctx).Table("game_versions AS v").
		Select("v.id AS version_id, v.version, v.file_size, v.created_at, v.id = g.current_version_id AS is_current").
		Joins("JOIN games AS g ON g.id = v.game_id AND g.author_id = v.author_id").
		Where("g.id = ? AND g.author_id = ? AND g.status = ? AND v.status = ?", gameID, authorID, Published, Published).
		Order("v.version DESC").Scan(&rows).Error
	if err == nil && len(rows) == 0 {
		return nil, ErrGameNotFound
	}
	return rows, err
}

func (repo *GameRepo) switchVersion(ctx context.Context, authorID, gameID, versionID uint, rollback bool) (GameVersion, error) {
	var target GameVersion
	err := repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 先锁游戏行，同一游戏的版本分配和指针切换串行完成。
		lock := clause.Locking{Strength: "UPDATE"}
		var g Game
		if err := tx.Clauses(lock).Where("id = ? AND author_id = ? AND status = ? AND current_version_id IS NOT NULL", gameID, authorID, Published).First(&g).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrGameNotFound
			}
			return err
		}
		query := tx.Clauses(lock).Where("id = ? AND author_id = ?", versionID, authorID)
		if rollback {
			query = query.Where("game_id = ? AND status = ?", gameID, Published)
		}
		if err := query.First(&target).Error; err != nil {
			return err
		}
		if rollback {
			if *g.CurrentVersionID == target.ID {
				return errCurrentVersion
			}
		} else {
			if target.Status != Ready || target.GameID != nil || target.EntryKey == "" {
				return ErrPackageNotReady
			}
			// 回滚不会释放版本号，后续更新从历史最大版本号继续递增。
			var latest uint
			if err := tx.Model(&GameVersion{}).Where("game_id = ?", gameID).Select("COALESCE(MAX(version), 0)").Scan(&latest).Error; err != nil {
				return err
			}
			target.Version = latest + 1
			if err := tx.Model(&target).Updates(map[string]any{"game_id": gameID, "version": target.Version, "status": Published}).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&g).UpdateColumn("current_version_id", target.ID).Error; err != nil || rollback {
			return err
		}
		return retireOldVersions(tx, gameID, target.ID)
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return GameVersion{}, ErrPackageNotFound
	}
	return target, err
}
