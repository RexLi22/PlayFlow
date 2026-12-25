package game

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	UploadRoot     = ".run/uploads"
	gamePackageExt = ".zip"

	MaxGameSize int64 = 200 << 20

	maxUploadBodySize int64 = MaxGameSize + (1 << 20)
)

type packageUploader interface {
	Upload(context.Context, uint, io.Reader, int64) (*GameVersion, error)
}
type GameHandler struct {
	packages packageUploader
	service  *GameService
}

func NewGameHandler(gs *GameService, packages packageUploader) *GameHandler {
	return &GameHandler{service: gs, packages: packages}
}

func (gh *GameHandler) UploadGame(c *gin.Context) {
	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}

	defer func() {
		if form := c.Request.MultipartForm; form != nil {
			if err := form.RemoveAll(); err != nil {
				log.Printf("remove multipart temporary files: %v", err)
			}
		}
	}()

	file, ok := gh.ReadGameFile(c)
	if !ok {
		return
	}

	src, err := file.Open()
	if err != nil {
		c.JSON(500, gin.H{"error": "cannot open package"})
		return
	}
	defer src.Close()
	submitPackage(c, gh.packages, src, file.Size)
}

func submitPackage(c *gin.Context, p packageUploader, r io.Reader, size int64) bool {
	v, err := p.Upload(c.Request.Context(), c.GetUint("accountID"), r, size)
	if err != nil {
		log.Printf("submit package: %v", err)
		c.JSON(503, gin.H{"error": "cannot submit package"})
		return false
	}
	c.JSON(http.StatusAccepted, v)
	return true
}

func (gh *GameHandler) ReadGameFile(c *gin.Context) (*multipart.FileHeader, bool) {
	if c.Request.ContentLength > maxUploadBodySize {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{
			"message": "request body exceeds 201 MiB",
		})
		return nil, false
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUploadBodySize)

	file, err := c.FormFile("file")
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{
				"error": "request body exceeds 201 MiB",
			})
			return nil, false
		}

		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid multipart request or missing file",
		})
		return nil, false
	}

	if file.Size <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "file must not be empty",
		})
		return nil, false
	}

	if file.Size > MaxGameSize {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{
			"error": "file exceeds 200 MiB",
		})
		return nil, false
	}

	if !isGamePackage(file.Filename) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "only .zip game packages are supported"})
		return nil, false
	}

	return file, true
}

func isGamePackage(filename string) bool {
	return strings.EqualFold(filepath.Ext(filename), gamePackageExt)
}

func (gh *GameHandler) SaveUploadedFile(file *multipart.FileHeader, dst string) error {
	src, err := file.Open()
	if err != nil {
		return err
	}
	defer src.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}

	_, copyErr := io.Copy(out, src)
	closeErr := out.Close()

	if copyErr != nil || closeErr != nil {
		if removeErr := os.Remove(dst); removeErr != nil {
			log.Printf("remove incomplete upload %s: %v", dst, removeErr)
		}

		if copyErr != nil {
			return fmt.Errorf("copy uploaded file: %w", copyErr)
		}
		return fmt.Errorf("close destination file: %w", closeErr)
	}
	return nil
}

// 生成随机文件名
func randHex(n int) (string, error) {
	data := make([]byte, n)
	if _, err := rand.Read(data); err != nil {
		return "", fmt.Errorf("generate random bytes: %w", err)
	}
	return hex.EncodeToString(data), nil
}

// 生成完整访问地址
func buildAbsoluteURL(c *gin.Context, urlPath string) string {
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}

	return fmt.Sprintf(
		"%s://%s%s",
		scheme,
		c.Request.Host,
		urlPath,
	)
}

func (gh *GameHandler) PublishGame(c *gin.Context) {
	var req PublishGameRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid JSON request",
		})
		return
	}

	accountID := c.GetUint("accountID")
	username := c.GetString("username")
	if accountID == 0 || username == "" {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "missing authenticated identity",
		})
		return
	}

	game := &Game{
		AuthorID:    accountID,
		Username:    username,
		Title:       req.Title,
		Description: req.Description,
		CoverURL:    req.CoverURL,
	}

	if err := gh.service.Publish(c.Request.Context(), game, req.PackageID); err != nil {
		if errors.Is(err, ErrPackageNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "package not found"})
		} else if errors.Is(err, ErrPackageNotReady) {
			c.JSON(http.StatusConflict, gin.H{"error": "package is not ready or already published"})
		} else if errors.Is(err, ErrInvalidGame) {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": err.Error(),
			})
		} else {
			log.Printf("publish game failed: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "failed to publish game",
			})
		}
		return
	}

	c.JSON(http.StatusOK, game)
}

func (gh *GameHandler) ListByAuthorID(c *gin.Context) {
	var req ListByAuthorIDRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}

	games, err := gh.service.ListByAuthorID(c.Request.Context(), req.AuthorID)
	if err != nil {
		log.Printf("list games by author failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list games"})
		return
	}
	if games == nil {
		games = []Game{}
	}
	c.JSON(http.StatusOK, games)
}

func (gh *GameHandler) GetGameDetail(c *gin.Context) {
	var req GetGameDetailRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}

	game, err := gh.service.GetDetail(c.Request.Context(), req.ID)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidGame):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, ErrGameNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "game not found"})
		default:
			log.Printf("get game detail failed: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "failed to get game detail",
			})
		}
		return
	}

	c.JSON(http.StatusOK, game)
}

func (gh *GameHandler) ListVersions(c *gin.Context) {
	var req struct {
		GameID uint `json:"game_id" binding:"required"`
	}
	if c.ShouldBindJSON(&req) != nil {
		c.JSON(400, gin.H{"error": "game_id is required"})
		return
	}
	rows, err := gh.service.listVersions(c.Request.Context(), c.GetUint("accountID"), req.GameID)
	if err != nil {
		versionError(c, err)
		return
	}
	var current uint
	for _, row := range rows {
		if row.IsCurrent {
			current = row.VersionID
			break
		}
	}
	c.JSON(http.StatusOK, gin.H{"game_id": req.GameID, "current_version_id": current, "versions": rows})
}

func (gh *GameHandler) UpdateVersion(c *gin.Context) {
	var req struct {
		GameID    uint `json:"game_id" binding:"required"`
		PackageID uint `json:"package_id" binding:"required"`
	}
	if c.ShouldBindJSON(&req) != nil {
		c.JSON(400, gin.H{"error": "game_id and package_id are required"})
		return
	}
	gh.switchVersion(c, req.GameID, req.PackageID, false)
}

func (gh *GameHandler) RollbackVersion(c *gin.Context) {
	var req struct {
		GameID          uint `json:"game_id" binding:"required"`
		TargetVersionID uint `json:"target_version_id" binding:"required"`
	}
	if c.ShouldBindJSON(&req) != nil {
		c.JSON(400, gin.H{"error": "game_id and target_version_id are required"})
		return
	}
	gh.switchVersion(c, req.GameID, req.TargetVersionID, true)
}

func (gh *GameHandler) switchVersion(c *gin.Context, gameID, versionID uint, rollback bool) {
	ctx := c.Request.Context()
	v, err := gh.service.switchVersion(ctx, c.GetUint("accountID"), gameID, versionID, rollback)
	if err != nil {
		versionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"game_id": gameID, "current_version_id": v.ID, "version": v.Version})
}

func versionError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrGameNotFound), errors.Is(err, ErrPackageNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "game or version not found"})
	case errors.Is(err, ErrPackageNotReady), errors.Is(err, errCurrentVersion):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	default:
		log.Printf("game version operation: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "game version operation failed"})
	}
}
