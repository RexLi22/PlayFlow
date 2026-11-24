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
	if req.LatestID > 0 && req.LatestTime <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "latest_time and latest_id must be provided together",
		})
		return
	}

	viewerAccountID := c.GetUint("accountID")
	if viewerAccountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}

	resp, err := fh.service.ListByFollowing(
		c.Request.Context(),
		limit,
		latestBefore,
		req.LatestID,
		viewerAccountID,
	)
	if err != nil {
		log.Printf("list following feed failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list following feed"})
		return
	}

	c.JSON(http.StatusOK, resp)
}

func (fh *FeedHandler) ListLikesCount(c *gin.Context) {
	var req ListLikesCountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}

	limit := req.Limit
	if limit <= 0 || limit > MaxFeedLimit {
		limit = DefaultFeedLimit
	}

	var cursor *LikesCountCursor
	if req.LikesCountBefore != nil || req.IDBefore != nil {
		if req.LikesCountBefore == nil || req.IDBefore == nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "likes_count_before and id_before must be provided together",
			})
			return
		}

		likesCountBefore := *req.LikesCountBefore
		idBefore := *req.IDBefore

		if likesCountBefore < 0 {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "invalid cursor: likes_count_before must be >= 0",
			})
			return
		}
		if idBefore == 0 {
			if likesCountBefore != 0 {
				c.JSON(http.StatusBadRequest, gin.H{
					"error": "invalid cursor: id_before must be > 0",
				})
				return
			}
		} else {
			cursor = &LikesCountCursor{
				LikesCount: likesCountBefore,
				ID:         idBefore,
			}
		}
	}

	viewerAccountID := c.GetUint("accountID") // SoftJWTAuth 通过才有值，匿名为 0
	resp, err := fh.service.ListLikesCount(c.Request.Context(), limit, cursor, viewerAccountID)
	if err != nil {
		log.Printf("list likes count feed failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list likes count feed"})
		return
	}

	c.JSON(http.StatusOK, resp)
}

func (fh *FeedHandler) ListByPopularity(c *gin.Context) {
	var req ListByPopularityRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}

	limit := req.Limit
	if limit <= 0 || limit > MaxFeedLimit {
		limit = DefaultFeedLimit
	}

	viewerAccountID := c.GetUint("accountID") // SoftJWTAuth 通过才有值

	var latestPopularity int64
	var latestBefore time.Time
	var latestIDBefore uint

	if req.LatestPopularity < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "latest_popularity must be >= 0"})
		return
	}

	anyCursor := !req.LatestBefore.IsZero() || req.LatestIDBefore != nil
	if anyCursor {
		if req.LatestBefore.IsZero() || req.LatestIDBefore == nil || *req.LatestIDBefore == 0 {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "latest_before and latest_id_before must be provided together",
			})
			return
		}
		latestPopularity = req.LatestPopularity
		latestBefore = req.LatestBefore
		latestIDBefore = *req.LatestIDBefore
	}

	resp, err := fh.service.ListByPopularity(
		c.Request.Context(),
		limit,
		req.AsOf,
		req.Offset,
		viewerAccountID,
		latestPopularity,
		latestBefore,
		latestIDBefore,
	)
	if err != nil {
		log.Printf("list popularity feed failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list popularity feed"})
		return
	}

	c.JSON(http.StatusOK, resp)
}

func (fh *FeedHandler) ListByTag(c *gin.Context) {
	var req struct {
		TagName string `json:"tag_name"`
		Limit   int    `json:"limit"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}
	if req.TagName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tag_name is required"})
		return
	}

	limit := req.Limit
	if limit <= 0 || limit > MaxFeedLimit {
		limit = DefaultFeedLimit
	}

	viewerAccountID := c.GetUint("accountID")

	items, err := fh.service.ListByTag(c.Request.Context(), req.TagName, limit, viewerAccountID)
	if err != nil {
		log.Printf("list videos by tag failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list videos by tag"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"video_list": items})
}
