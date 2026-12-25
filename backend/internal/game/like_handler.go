package game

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
	if req.GameID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "game_id is required"})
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
		resp, err = lh.service.Like(c.Request.Context(), accountID, req.GameID)
	} else {
		resp, err = lh.service.Unlike(c.Request.Context(), accountID, req.GameID)
	}
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidGame):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, ErrGameNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "game not found"})
		default:
			log.Printf("%s game failed: %v", action, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to " + action + " game"})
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
	if req.GameID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "game_id is required"})
		return
	}

	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}

	liked, err := lh.service.IsLiked(c.Request.Context(), accountID, req.GameID)
	if err != nil {
		if errors.Is(err, ErrInvalidGame) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		log.Printf("get like state failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get like state"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"game_id": req.GameID, "is_liked": liked})
}

func (lh *LikeHandler) ListMyLikedGames(c *gin.Context) {
	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}

	games, err := lh.service.ListLikedGames(c.Request.Context(), accountID)
	if err != nil {
		log.Printf("list liked games failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list liked games"})
		return
	}
	if games == nil {
		games = []Game{}
	}
	c.JSON(http.StatusOK, games)
}
