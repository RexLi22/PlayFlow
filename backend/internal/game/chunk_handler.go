package game

import (
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	redis2 "playflow/internal/middleware/redis"
	"time"

	"github.com/gin-gonic/gin"
)

const sessionTTL = 24 * time.Hour

var errChunkCacheUnavailable = errors.New("chunk upload requires redis")

type ChunkUploadHandler struct {
	packages packageUploader
	cache    *redis2.Client
}

func NewChunkUploadHandler(cache *redis2.Client, packages packageUploader) *ChunkUploadHandler {
	return &ChunkUploadHandler{cache: cache, packages: packages}
}

//key:v1:chunk_upload:<uploadID>  value:整个会话 JSON  ttl:24h
func (h *ChunkUploadHandler) sessionKey(uploadID string) string {
	return h.cache.Key("chunk_upload:%s", uploadID)
}

// hashKey 按 accountID + fileHash 隔离：不同用户传同一个文件不会共享会话。
//
//key:chunk_upload_hash:<accountID>:<fileHash>  value:uploadID 字符串  ttl:24h
func (h *ChunkUploadHandler) hashKey(accountID uint, fileHash string) string {
	return h.cache.Key("chunk_upload_hash:%d:%s", accountID, fileHash)
}

func (h *ChunkUploadHandler) getSession(
	c *gin.Context,
	uploadID string,
) (*ChunkUploadSession, error) {
	if h.cache == nil {
		return nil, errChunkCacheUnavailable
	}

	b, err := h.cache.GetBytes(c.Request.Context(), h.sessionKey(uploadID))
	if err != nil {
		return nil, fmt.Errorf("upload session not found")
	}

	var session ChunkUploadSession
	if err := json.Unmarshal(b, &session); err != nil {
		return nil, fmt.Errorf("invalid session data")
	}
	return &session, nil
}

func (h *ChunkUploadHandler) saveSession(
	c *gin.Context,
	session *ChunkUploadSession,
) error {
	if h.cache == nil {
		return errChunkCacheUnavailable
	}

	b, err := json.Marshal(session)
	if err != nil {
		return err
	}
	return h.cache.SetBytes(
		c.Request.Context(),
		h.sessionKey(session.UploadID),
		b,
		sessionTTL,
	)
}

func (h *ChunkUploadHandler) InitChunkUpload(c *gin.Context) {
	if h.cache == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": errChunkCacheUnavailable.Error()})
		return
	}

	var req InitChunkUploadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}

	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}

	if !isGamePackage(req.Filename) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "only .zip game packages are supported"})
		return
	}
	if req.TotalChunks > 10000 || int64(req.TotalChunks) != 1+(req.FileSize-1)/req.ChunkSize || len(req.FileHash) > 128 {
		c.JSON(400, gin.H{"error": "invalid chunk parameters"})
		return
	}
	if req.FileSize > MaxGameSize {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file size exceeds 200MB limit"})
		return
	}

	// 同一个账号 + 同一个文件哈希 → 复用已有会话（断点续传）
	hashKey := h.hashKey(accountID, req.FileHash)
	existingID, err := h.cache.GetBytes(c.Request.Context(), hashKey)
	if err == nil && len(existingID) > 0 {
		session, sessErr := h.getSession(c, string(existingID))
		if sessErr == nil {
			// 续传也要续期，避免用户刚回来会话就过期
			_ = h.cache.SetBytes(c.Request.Context(), hashKey, existingID, sessionTTL)
			_ = h.saveSession(c, session)

			c.JSON(http.StatusOK, gin.H{
				"upload_id":       session.UploadID,
				"uploaded_chunks": session.UploadedChunks(),
			})
			return
		}
	}

	id, _ := randHex(16) // 忽略错误：rand 失败时 uploadID 前缀为空，仍有时间戳兜底
	uploadID := id + fmt.Sprintf("%d", time.Now().UnixNano())
	session := &ChunkUploadSession{
		UploadID:     uploadID,
		AccountID:    accountID,
		Filename:     req.Filename,
		FileSize:     req.FileSize,
		ChunkSize:    req.ChunkSize,
		TotalChunks:  req.TotalChunks,
		FileHash:     req.FileHash,
		UploadedBits: make([]bool, req.TotalChunks),
	}

	if err := h.saveSession(c, session); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create session"})
		return
	}

	if err := h.cache.SetBytes(c.Request.Context(), hashKey, []byte(uploadID), sessionTTL); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create session"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"upload_id":       uploadID,
		"uploaded_chunks": []int{},
	})
}

func (h *ChunkUploadHandler) UploadChunk(c *gin.Context) {
	if h.cache == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": errChunkCacheUnavailable.Error()})
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUploadBodySize)
	var req UploadChunkRequest
	if err := c.ShouldBind(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid chunk request"})
		return
	}

	session, err := h.getSession(c, req.UploadID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}
	if session.AccountID != accountID {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		return
	}

	if req.ChunkIndex < 0 || req.ChunkIndex >= session.TotalChunks {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid chunk_index"})
		return
	}

	// 已传过：直接成功，不覆盖、不重算
	if session.UploadedBits[req.ChunkIndex] {
		c.JSON(http.StatusOK, gin.H{"chunk_index": req.ChunkIndex})
		return
	}

	f, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing file"})
		return
	}

	expected := session.ChunkSize
	if req.ChunkIndex == session.TotalChunks-1 {
		expected = session.FileSize - int64(req.ChunkIndex)*session.ChunkSize
	}
	if f.Size != expected {
		c.JSON(400, gin.H{"error": "unexpected chunk size"})
		return
	}
	chunkFile, err := f.Open()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read chunk"})
		return
	}
	defer chunkFile.Close()

	// 1) 先算分片 MD5
	hash := md5.New()
	//该步读取将指针移到最后了
	if _, err := io.Copy(hash, chunkFile); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to hash chunk"})
		return
	}
	actualHash := fmt.Sprintf("%x", hash.Sum(nil))
	//校验
	if actualHash != req.ChunkHash {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":    "chunk hash mismatch",
			"expected": req.ChunkHash,
			"actual":   actualHash,
		})
		return
	}

	// 2) 落盘到 UploadRoot/tmp/<uploadID>/<index>
	tmpDir := filepath.Join(UploadRoot, "tmp", req.UploadID)
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create temp dir"})
		return
	}

	chunkPath := filepath.Join(tmpDir, fmt.Sprintf("%d", req.ChunkIndex))
	//把指针移到开头，Seek 用来移动"文件读取指针"的位置
	if _, seekErr := chunkFile.Seek(0, io.SeekStart); seekErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read chunk"})
		return
	}

	dst, err := os.Create(chunkPath)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save chunk"})
		return
	}
	defer dst.Close()

	if _, err := io.Copy(dst, chunkFile); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save chunk"})
		return
	}

	// 3) 更新会话
	session.UploadedBits[req.ChunkIndex] = true
	if err := h.saveSession(c, session); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update session"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"chunk_index": req.ChunkIndex})
}

func (h *ChunkUploadHandler) ChunkStatus(c *gin.Context) {
	if h.cache == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": errChunkCacheUnavailable.Error()})
		return
	}

	var req ChunkStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}

	session, err := h.getSession(c, req.UploadID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}
	if session.AccountID != accountID {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"upload_id":       session.UploadID,
		"uploaded_chunks": session.UploadedChunks(),
		"total_chunks":    session.TotalChunks,
	})
}

func (h *ChunkUploadHandler) CompleteChunkUpload(c *gin.Context) {
	if h.cache == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": errChunkCacheUnavailable.Error()})
		return
	}

	var req CompleteChunkUploadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}

	session, err := h.getSession(c, req.UploadID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}
	if session.AccountID != accountID {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		return
	}

	// 缺块检查；missing 最多显示 5
	if !session.IsComplete() {
		missing := 0
		for _, uploaded := range session.UploadedBits {
			if !uploaded {
				missing++
				if missing > 5 {
					missing = 5
					break
				}
			}
		}
		c.JSON(http.StatusBadRequest, gin.H{
			"error":     "not all chunks uploaded",
			"missing":   missing,
			"completed": len(session.UploadedChunks()),
			"total":     session.TotalChunks,
		})
		return
	}

	tmpDir := filepath.Join(UploadRoot, "tmp", session.UploadID)
	merged, err := os.CreateTemp("", "playflow-merged-*.zip")
	if err != nil {
		c.JSON(500, gin.H{"error": "cannot create temporary package"})
		return
	}
	defer os.Remove(merged.Name())
	defer merged.Close()
	hash := md5.New()
	var total int64
	for i := 0; i < session.TotalChunks; i++ {
		part, err := os.Open(filepath.Join(tmpDir, fmt.Sprint(i)))
		if err != nil {
			c.JSON(400, gin.H{"error": "missing chunk"})
			return
		}
		n, err := io.Copy(io.MultiWriter(merged, hash), io.LimitReader(part, session.FileSize-total+1))
		part.Close()
		if err != nil || n > session.FileSize-total {
			c.JSON(400, gin.H{"error": "invalid chunk data"})
			return
		}
		total += n
	}
	if total != session.FileSize || fmt.Sprintf("%x", hash.Sum(nil)) != session.FileHash {
		c.JSON(400, gin.H{"error": "package size or MD5 mismatch"})
		return
	}
	if _, err := merged.Seek(0, 0); err != nil {
		c.JSON(500, gin.H{"error": "cannot read package"})
		return
	}
	if !submitPackage(c, h.packages, merged, total) {
		return
	}
	_ = os.RemoveAll(tmpDir)
	_ = h.cache.Del(c.Request.Context(), h.sessionKey(session.UploadID))
	_ = h.cache.Del(c.Request.Context(), h.hashKey(accountID, session.FileHash))
}
