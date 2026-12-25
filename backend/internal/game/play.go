package game

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"path"
	cacheclient "playflow/internal/middleware/redis"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"playflow/internal/storage"
)

type Player struct {
	Cache *cacheclient.Client
	DB    *gorm.DB
	Store *storage.Store
}

// 游戏和版本都必须已发布，直接查询数据库，避免使用过期的 Feed 缓存。
func (p *Player) publishedVersions(c *gin.Context) *gorm.DB {
	return p.DB.WithContext(c.Request.Context()).Model(&GameVersion{}).
		Joins("JOIN games ON games.id = game_versions.game_id").
		Where("games.status = ? AND game_versions.status = ?", Published, Published)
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
	err := p.publishedVersions(c).
		Where("games.id = ? AND games.current_version_id = game_versions.id", req.GameID).
		Take(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(404, gin.H{"error": "game is not available"})
		return
	}
	if err != nil || v.EntryKey != v.ResourcePrefix+"index.html" || !releasePrefix.MatchString(v.ResourcePrefix) {
		c.JSON(503, gin.H{"error": "game entry unavailable"})
		return
	}
	entry, err := p.Store.Sign(c.Request.Context(), v.EntryKey)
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

var releasePrefix = regexp.MustCompile("^releases/[0-9a-f]{32}/$")

// 只为已发布的配套文件提供内部读取路径。入口 HTML 永远不能走匿名资源通道。
func publicAsset(uri string) (string, string, bool) {
	u, err := url.ParseRequestURI(uri)
	if err != nil || !strings.HasPrefix(u.Path, "/games/releases/") || path.Clean(u.Path) != u.Path || strings.ContainsAny(u.Path, "\\%?#\x00\r\n") {
		return "", "", false
	}
	key := strings.TrimPrefix(u.Path, "/games/")
	parts := strings.SplitN(key, "/", 3)
	if len(parts) != 3 {
		return "", "", false
	}
	prefix := "releases/" + parts[1] + "/"
	ext := strings.ToLower(path.Ext(key))
	return key, prefix, releasePrefix.MatchString(prefix) && ext != ".html" && mimeTypes[ext] != ""
}

func (p *Player) Resource(c *gin.Context) {
	key, prefix, ok := publicAsset(c.GetHeader("X-Asset-URI"))
	if !ok {
		c.Status(403)
		return
	}
	var count int64
	// 旧页面仍按原版本目录加载资源，更新和回滚都不影响正在进行的游戏。
	if err := p.publishedVersions(c).Where("game_versions.resource_prefix = ?", prefix).Count(&count).Error; err != nil {
		c.Status(503)
		return
	}
	if count != 1 {
		c.Status(403)
		return
	}
	signed, err := p.Store.Sign(c.Request.Context(), key)
	if err != nil {
		c.Status(503)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("X-Asset-Path", signed.RequestURI())
	c.Header("X-Asset-Host", signed.Host)
	c.Status(204)
}
