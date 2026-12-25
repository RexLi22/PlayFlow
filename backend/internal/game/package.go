package game

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"playflow/internal/storage"
)

const (
	Uploaded             = "UPLOADED"
	Processing           = "PROCESSING"
	Ready                = "READY"
	Failed               = "FAILED"
	Published            = "PUBLISHED"
	EventPackageUploaded = "package_uploaded"
)

type GameVersion struct {
	ID             uint      `gorm:"primaryKey" json:"package_id"`
	GameID         *uint     `gorm:"uniqueIndex:game_version" json:"game_id,omitempty"`
	Version        uint      `gorm:"uniqueIndex:game_version" json:"version"`
	AuthorID       uint      `gorm:"index;not null" json:"-"`
	PackageKey     string    `gorm:"size:255;uniqueIndex" json:"-"`
	ResourcePrefix string    `gorm:"size:100;uniqueIndex" json:"-"`
	EntryKey       string    `gorm:"size:255" json:"-"`
	FileSize       int64     `json:"file_size"`
	Status         string    `gorm:"size:16;not null" json:"status"`
	ErrorMessage   string    `gorm:"size:255" json:"error_message,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"-"`
}

type Packages struct {
	DB    *gorm.DB
	Store objectStore
}

func (p *Packages) Upload(ctx context.Context, author uint, r io.Reader, size int64) (*GameVersion, error) {
	id, err := randHex(16)
	if err != nil {
		return nil, err
	}
	v := &GameVersion{AuthorID: author, FileSize: size, Status: Uploaded,
		PackageKey: fmt.Sprintf("%d/%s.zip", author, id), ResourcePrefix: "releases/" + id + "/"}
	v.EntryKey = v.ResourcePrefix + "index.html"
	if err := p.Store.Put(ctx, storage.Packages, v.PackageKey, r, size, "application/zip"); err != nil {
		return nil, err
	}
	err = p.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(v).Error; err != nil {
			return err
		}
		return tx.Create(&OutboxMsg{PackageID: v.ID, EventType: EventPackageUploaded, Status: OutboxStatusPending}).Error
	})
	if err != nil {
		// 提交响应丢失时事务可能已经成功，确认没有关联记录后才能删除对象。
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var n int64
		if check := p.DB.WithContext(cleanup).Model(&GameVersion{}).Where("package_key = ?", v.PackageKey).Count(&n); check.Error == nil && n == 0 {
			_ = p.Store.Remove(cleanup, storage.Packages, v.PackageKey)
		}
		return nil, err
	}
	return v, nil
}

func (p *Packages) Status(c *gin.Context) {
	var req struct {
		PackageID uint `json:"package_id" binding:"required"`
	}
	if c.ShouldBindJSON(&req) != nil {
		c.JSON(400, gin.H{"error": "package_id is required"})
		return
	}
	var v GameVersion
	err := p.DB.WithContext(c.Request.Context()).Where("id = ? AND author_id = ?", req.PackageID, c.GetUint("accountID")).First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(404, gin.H{"error": "package not found"})
		return
	}
	if err != nil {
		c.JSON(500, gin.H{"error": "package lookup failed"})
		return
	}
	c.JSON(http.StatusOK, v)
}

// 进程中断后，重投的消息可以继续处理同一份原始游戏包。
func (p *Packages) Process(ctx context.Context, id uint) error {
	var v GameVersion
	if err := p.DB.WithContext(ctx).First(&v, id).Error; err != nil {
		// 已淘汰版本可能收到延迟重投的上传消息。
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if v.Status != Uploaded && v.Status != Processing {
		return nil
	}
	if err := p.DB.WithContext(ctx).Model(&v).Where("status = ?", Uploaded).Update("status", Processing).Error; err != nil {
		return err
	}
	status, message := Ready, ""
	processing, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := unpack(processing, p.Store, &v); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Printf("package %d: %v", id, err)
		status, message = Failed, "package processing failed"
		var invalid invalidPackage
		if errors.As(err, &invalid) {
			message = invalid.Error()
		}
	}
	return p.DB.WithContext(ctx).Model(&v).Where("status = ?", Processing).Updates(map[string]any{"status": status, "error_message": message}).Error
}
