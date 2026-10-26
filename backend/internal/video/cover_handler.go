package video

import (
	"errors"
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
	MaxCoverSize int64 = 10 << 20

	maxCoverBodySize int64 = MaxCoverSize + (1 << 20)
)

func (vh *VideoHandler) ReadCoverFile(
	c *gin.Context,
) (*multipart.FileHeader, bool) {
	if c.Request.ContentLength > maxCoverBodySize {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{
			"error": "request body exceeds 11 MiB",
		})
		return nil, false
	}

	c.Request.Body = http.MaxBytesReader(
		c.Writer,
		c.Request.Body,
		maxCoverBodySize,
	)

	file, err := c.FormFile("file")
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{
				"error": "request body exceeds 11 MiB",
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

	if file.Size > MaxCoverSize {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{
			"error": "file exceeds 10 MiB",
		})
		return nil, false
	}

	ext := strings.ToLower(filepath.Ext(file.Filename))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp":
		// 允许的图片后缀。
	default:
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "only .jpg/.jpeg/.png/.webp is allowed",
		})
		return nil, false
	}

	return file, true
}

func (vh *VideoHandler) UploadCover(c *gin.Context) {
	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "missing authenticated identity",
		})
		return
	}

	defer func() {
		if form := c.Request.MultipartForm; form != nil {
			if err := form.RemoveAll(); err != nil {
				log.Printf("remove multipart temporary files: %v", err)
			}
		}
	}()

	file, ok := vh.ReadCoverFile(c)
	if !ok {
		return
	}

	authorDir := strconv.FormatUint(uint64(accountID), 10)
	dateDir := time.Now().Format("20060102")

	diskDir := filepath.Join(
		UploadRoot,
		"covers",
		authorDir,
		dateDir,
	)

	if err := os.MkdirAll(diskDir, 0o755); err != nil {
		log.Printf("create cover upload directory: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "failed to save cover",
		})
		return
	}

	randomName, err := randHex(16)
	if err != nil {
		log.Printf("generate cover filename: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "failed to generate filename",
		})
		return
	}

	ext := strings.ToLower(filepath.Ext(file.Filename))
	filename := randomName + ext
	diskPath := filepath.Join(diskDir, filename)

	if err := vh.SaveUploadedFile(file, diskPath); err != nil {
		log.Printf("save uploaded cover: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "failed to save cover",
		})
		return
	}

	urlPath := path.Join(
		"/static",
		"covers",
		authorDir,
		dateDir,
		filename,
	)
	coverURL := buildAbsoluteURL(c, urlPath)

	c.JSON(http.StatusOK, gin.H{
		"url":       coverURL,
		"cover_url": coverURL,
	})
}
