package game

import (
	"errors"
	"log"
	"net/http"
	cacheclient "playflow/internal/middleware/redis"
	"playflow/internal/storage"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type Player struct {
	Cache *cacheclient.Client
	DB    *gorm.DB
	Store *storage.Store
}

func (p *Player) Launch(c *gin.Context) {
	var req struct {
		GameID uint `json:"game_id" binding:"required"`
	}
	if c.ShouldBindJSON(&req) != nil {
		c.JSON(400, gin.H{"error": "game_id is required"})
		return
	}
	var v GameVersion
	// 入口始终读取当前已发布版本，避免使用过期的 Feed 缓存。
	err := p.DB.WithContext(c.Request.Context()).Model(&GameVersion{}).
		Joins("JOIN games ON games.id = game_versions.game_id").
		Where("games.status = ? AND game_versions.status = ?", Published, Published).
		Where("games.id = ? AND games.current_version_id = game_versions.id", req.GameID).
		Take(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(404, gin.H{"error": "game is not available"})
		return
	}
	if err != nil || v.EntryKey != v.ResourcePrefix+"index.html" || !storage.ValidReleasePrefix(v.ResourcePrefix) {
		c.JSON(503, gin.H{"error": "game entry unavailable"})
		return
	}
	entry, err := p.Store.SignEntry(c.Request.Context(), v.EntryKey)
	if err != nil {
		c.JSON(503, gin.H{"error": "cannot sign game entry"})
		return
	}
	// 统计异常不能阻止玩家获取已签发的入口。
	if err := p.recordLaunch(c.Request.Context(), req.GameID, c.GetUint("accountID")); err != nil {
		log.Printf("record launch for game %d: %v", req.GameID, err)
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"game_id": req.GameID, "version": v.Version, "entry_url": entry.String(), "expires_in": int(storage.EntryTTL.Seconds())})
}
