package social

import (
	"errors"
	"feed-video/internal/account"
	"log"
	"net/http"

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
	if req.VloggerID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "vlogger_id is required"})
		return
	}

	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}

	social := &Social{FollowerID: accountID, VloggerID: req.VloggerID}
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
	if req.VloggerID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "vlogger_id is required"})
		return
	}

	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}

	social := &Social{FollowerID: accountID, VloggerID: req.VloggerID}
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
	case errors.Is(err, ErrVloggerNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": ErrVloggerNotFound.Error()})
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

	vloggerID := req.VloggerID
	if vloggerID == 0 {
		vloggerID = c.GetUint("accountID")
		if vloggerID == 0 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
			return
		}
	}

	followers, err := h.service.GetAllFollowers(c.Request.Context(), vloggerID)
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

	followerCount, _ := h.service.CountFollowers(c.Request.Context(), vloggerID)
	c.JSON(http.StatusOK, GetAllFollowersResponse{
		Followers:     followers,
		FollowerCount: followerCount,
	})
}

func (h *SocialHandler) GetAllVloggers(c *gin.Context) {
	var req GetAllVloggersRequest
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

	vloggers, err := h.service.GetAllVloggers(c.Request.Context(), followerID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "account not found"})
			return
		}
		log.Printf("list vloggers failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list vloggers"})
		return
	}
	if vloggers == nil {
		vloggers = []*account.Account{}
	}

	vloggerCount, _ := h.service.CountVloggers(c.Request.Context(), followerID)
	c.JSON(http.StatusOK, GetAllVloggersResponse{
		Vloggers:     vloggers,
		VloggerCount: vloggerCount,
	})
}

func (h *SocialHandler) GetCounts(c *gin.Context) {
	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}

	followerCount, _ := h.service.CountFollowers(c.Request.Context(), accountID)
	vloggerCount, _ := h.service.CountVloggers(c.Request.Context(), accountID)

	c.JSON(http.StatusOK, SocialCounts{
		FollowerCount: followerCount,
		VloggerCount:  vloggerCount,
	})
}
