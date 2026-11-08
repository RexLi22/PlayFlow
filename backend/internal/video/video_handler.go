package video

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	UploadRoot = ".run/uploads"

	MaxVideoSize int64 = 200 << 20

	maxUploadBodySize int64 = MaxVideoSize + (1 << 20)
)

type VideoHandler struct {
	service *VideoService
}

func NewVideoHandler(vs *VideoService) *VideoHandler {
	return &VideoHandler{service: vs}
}

func (vh *VideoHandler) UploadVideo(c *gin.Context) {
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

	file, ok := vh.ReadVideoFile(c)
	if !ok {
		return
	}

	authorDir := strconv.FormatUint(uint64(accountID), 10)
	dateDir := time.Now().Format("20060102")
	diskDir := filepath.Join(UploadRoot, "/videos", authorDir, dateDir)

	if err := os.MkdirAll(diskDir, 0o755); err != nil {
		log.Printf("create video upload directory: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "failed to save video",
		})
		return
	}

	randomName, err := randHex(10)
	if err != nil {
		log.Printf("generate video filename: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate filename"})
		return
	}
	filename := randomName + ".mp4"
	diskPath := filepath.Join(diskDir, filename)

	if err := vh.SaveUploadedFile(file, diskPath); err != nil {
		log.Printf("save uploaded video: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "failed to save video",
		})
		return
	}

	urlPath := path.Join("/static", "videos", authorDir, dateDir, filename)
	videoUrl := buildAbsoluteURL(c, urlPath)

	c.JSON(http.StatusOK, gin.H{
		"url":      videoUrl,
		"play_url": videoUrl,
	})
}

func (vh *VideoHandler) ReadVideoFile(c *gin.Context) (*multipart.FileHeader, bool) {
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

	if file.Size > MaxVideoSize {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{
			"error": "file exceeds 200 MiB",
		})
		return nil, false
	}

	ext := strings.ToLower(filepath.Ext(file.Filename))
	if ext != ".mp4" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "only mp4 files are supported"})
		return nil, false
	}

	return file, true
}

func (vh *VideoHandler) SaveUploadedFile(file *multipart.FileHeader, dst string) error {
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

func (vh *VideoHandler) PublishVideo(c *gin.Context) {
	var req PublishVideoRequest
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

	video := &Video{
		AuthorID:    accountID,
		Username:    username,
		Title:       req.Title,
		Description: req.Description,
		PlayURL:     req.PlayURL,
		CoverURL:    req.CoverURL,
	}

	if err := vh.service.Publish(c.Request.Context(), video); err != nil {
		if errors.Is(err, ErrInvalidVideo) {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": err.Error(),
			})
		} else {
			log.Printf("publish video failed: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "failed to publish video",
			})
		}
		return
	}

	c.JSON(http.StatusOK, video)
}

func (vh *VideoHandler) ListByAuthorID(c *gin.Context) {
	var req ListByAuthorIDRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}

	videos, err := vh.service.ListByAuthorID(c.Request.Context(), req.AuthorID)
	if err != nil {
		log.Printf("list videos by author failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list videos"})
		return
	}
	if videos == nil {
		videos = []Video{}
	}
	c.JSON(http.StatusOK, videos)
}

func (vh *VideoHandler) GetVideoDetail(c *gin.Context) {
	var req GetVideoDetailRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}

	video, err := vh.service.GetDetail(c.Request.Context(), req.ID)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidVideo):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, ErrVideoNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "video not found"})
		default:
			log.Printf("get video detail failed: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "failed to get video detail",
			})
		}
		return
	}

	c.JSON(http.StatusOK, video)
}
