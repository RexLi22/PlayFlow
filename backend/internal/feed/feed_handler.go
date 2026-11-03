package feed

import (
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

type FeedHandler struct {
	service *FeedService
}

func NewFeedHandler(fs *FeedService) *FeedHandler {
	return &FeedHandler{service: fs}
}

func (fh *FeedHandler) ListLatest(c *gin.Context) {
	var req ListLatestRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}

	limit := req.Limit
	if limit <= 0 || limit > MaxFeedLimit {
		limit = DefaultFeedLimit
	}

	var latestBefore time.Time
	if req.LatestTime > 0 {
		latestBefore = time.UnixMilli(req.LatestTime)
	}

	viewerAccountID := c.GetUint("accountID") // SoftJWTAuth 通过才有值，匿名为 0

	resp, err := fh.service.ListLatest(c.Request.Context(), limit, latestBefore, req.LatestID, viewerAccountID)
	if err != nil {
		log.Printf("list latest feed failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list latest feed"})
		return
	}

	c.JSON(http.StatusOK, resp)
}

func (fh *FeedHandler) ListByFollowing(c *gin.Context) {
	var req ListByFollowingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}

	limit := req.Limit
	if limit <= 0 || limit > MaxFeedLimit {
		limit = DefaultFeedLimit
	}

	var latestBefore time.Time
	if req.LatestTime > 0 {
		latestBefore = time.Unix(req.LatestTime, 0)
	}

	viewerAccountID := c.GetUint("accountID")
	if viewerAccountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}

	resp, err := fh.service.ListByFollowing(c.Request.Context(), limit, latestBefore, viewerAccountID)
	if err != nil {
		log.Printf("list following feed failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list following feed"})
		return
	}

	c.JSON(http.StatusOK, resp)
}
