package social

import (
	"errors"
	"log"
	"net/http"
	"playflow/internal/account"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type SocialHandler struct {
	service *SocialService
}

func NewSocialHandler(service *SocialService) *SocialHandler {
	return &SocialHandler{service: service}
}

func (h *SocialHandler) Follow(c *gin.Context) {
	var req FollowRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}
	if req.CreatorID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "creator_id is required"})
		return
	}

	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}

	social := &Social{FollowerID: accountID, CreatorID: req.CreatorID}
	if err := h.service.Follow(c.Request.Context(), social); err != nil {
		h.writeSocialError(c, err, "follow")
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "followed"})
}

func (h *SocialHandler) Unfollow(c *gin.Context) {
	var req UnfollowRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}
	if req.CreatorID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "creator_id is required"})
		return
	}

	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}

	social := &Social{FollowerID: accountID, CreatorID: req.CreatorID}
	if err := h.service.Unfollow(c.Request.Context(), social); err != nil {
		h.writeSocialError(c, err, "unfollow")
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "unfollowed"})
}

func (h *SocialHandler) writeSocialError(c *gin.Context, err error, action string) {
	switch {
	case errors.Is(err, ErrFollowSelf):
		c.JSON(http.StatusBadRequest, gin.H{"error": ErrFollowSelf.Error()})
	case errors.Is(err, ErrAlreadyFollow):
		c.JSON(http.StatusConflict, gin.H{"error": ErrAlreadyFollow.Error()})
	case errors.Is(err, ErrNotFollowed):
		c.JSON(http.StatusBadRequest, gin.H{"error": ErrNotFollowed.Error()})
	case errors.Is(err, ErrCreatorNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": ErrCreatorNotFound.Error()})
	default:
		log.Printf("%s failed: %v", action, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to " + action})
	}
}

func (h *SocialHandler) GetAllFollowers(c *gin.Context) {
	var req GetAllFollowersRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}

	creatorID := req.CreatorID
	if creatorID == 0 {
		creatorID = c.GetUint("accountID")
		if creatorID == 0 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
			return
		}
	}

	followers, err := h.service.GetAllFollowers(c.Request.Context(), creatorID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "account not found"})
			return
		}
		log.Printf("list followers failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list followers"})
		return
	}
	if followers == nil {
		followers = []*account.Account{}
	}

	followerCount, _ := h.service.CountFollowers(c.Request.Context(), creatorID)
	c.JSON(http.StatusOK, GetAllFollowersResponse{
		Followers:     followers,
		FollowerCount: followerCount,
	})
}

func (h *SocialHandler) GetAllCreators(c *gin.Context) {
	var req GetAllCreatorsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}

	followerID := req.FollowerID
	if followerID == 0 {
		followerID = c.GetUint("accountID")
		if followerID == 0 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
			return
		}
	}

	creators, err := h.service.GetAllCreators(c.Request.Context(), followerID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "account not found"})
			return
		}
		log.Printf("list creators failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list creators"})
		return
	}
	if creators == nil {
		creators = []*account.Account{}
	}

	creatorCount, _ := h.service.CountCreators(c.Request.Context(), followerID)
	c.JSON(http.StatusOK, GetAllCreatorsResponse{
		Creators:     creators,
		CreatorCount: creatorCount,
	})
}

func (h *SocialHandler) GetCounts(c *gin.Context) {
	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}

	followerCount, _ := h.service.CountFollowers(c.Request.Context(), accountID)
	creatorCount, _ := h.service.CountCreators(c.Request.Context(), accountID)

	c.JSON(http.StatusOK, SocialCounts{
		FollowerCount: followerCount,
		CreatorCount:  creatorCount,
	})
}
