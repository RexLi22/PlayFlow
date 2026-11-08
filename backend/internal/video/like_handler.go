package video

import (
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
)

type LikeHandler struct {
	service *LikeService
}

func NewLikeHandler(service *LikeService) *LikeHandler {
	return &LikeHandler{service: service}
}

func (lh *LikeHandler) Like(c *gin.Context) {
	lh.handleAction(c, true)
}

func (lh *LikeHandler) Unlike(c *gin.Context) {
	lh.handleAction(c, false)
}

func (lh *LikeHandler) handleAction(c *gin.Context, like bool) {
	var req LikeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}
	if req.VideoID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "video_id is required"})
		return
	}

	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}

	var (
		resp *LikeResponse
		err  error
	)
	action := "unlike"
	if like {
		action = "like"
		resp, err = lh.service.Like(c.Request.Context(), accountID, req.VideoID)
	} else {
		resp, err = lh.service.Unlike(c.Request.Context(), accountID, req.VideoID)
	}
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidVideo):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, ErrVideoNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "video not found"})
		default:
			log.Printf("%s video failed: %v", action, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to " + action + " video"})
		}
		return
	}

	c.JSON(http.StatusOK, resp)
}

func (lh *LikeHandler) IsLiked(c *gin.Context) {
	var req LikeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}
	if req.VideoID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "video_id is required"})
		return
	}

	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}

	liked, err := lh.service.IsLiked(c.Request.Context(), accountID, req.VideoID)
	if err != nil {
		if errors.Is(err, ErrInvalidVideo) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		log.Printf("get like state failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get like state"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"video_id": req.VideoID, "is_liked": liked})
}

func (lh *LikeHandler) ListMyLikedVideos(c *gin.Context) {
	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}

	videos, err := lh.service.ListLikedVideos(c.Request.Context(), accountID)
	if err != nil {
		log.Printf("list liked videos failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list liked videos"})
		return
	}
	if videos == nil {
		videos = []Video{}
	}
	c.JSON(http.StatusOK, videos)
}
