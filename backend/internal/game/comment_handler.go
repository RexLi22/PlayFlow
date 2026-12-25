package game

import (
	"errors"
	"log"
	"net/http"
	"playflow/internal/account"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type CommentHandler struct {
	service        *CommentService
	accountService *account.AccountService
}

func NewCommentHandler(service *CommentService, accountService *account.AccountService) *CommentHandler {
	return &CommentHandler{service: service, accountService: accountService}
}

func (h *CommentHandler) PublishComment(c *gin.Context) {
	var req PublishCommentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}
	if req.Content == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "content is required"})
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
	user, err := h.accountService.FindByID(c.Request.Context(), accountID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "account not found"})
			return
		}
		log.Printf("find comment author failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to publish comment"})
		return
	}
	comment := &Comment{
		Username: user.Username,
		GameID:   req.GameID,
		AuthorID: accountID,
		Content:  req.Content,
	}
	if err := h.service.Publish(c.Request.Context(), comment); err != nil {
		h.writeCommentError(c, err, "publish comment")
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "comment published successfully"})
}

func (h *CommentHandler) GetAllComments(c *gin.Context) {
	var req GetAllCommentsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}
	if req.GameID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "game_id is required"})
		return
	}

	comments, err := h.service.GetAll(c.Request.Context(), req.GameID)
	if err != nil {
		h.writeCommentError(c, err, "list comments")
		return
	}
	if comments == nil {
		comments = []Comment{}
	}

	c.JSON(http.StatusOK, comments)
}

func (h *CommentHandler) DeleteComment(c *gin.Context) {
	var req DeleteCommentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}

	accountID := c.GetUint("accountID")
	if accountID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing authenticated identity"})
		return
	}
	if req.CommentID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "comment_id is required"})
		return
	}

	if err := h.service.Delete(c.Request.Context(), req.CommentID, accountID); err != nil {
		h.writeCommentError(c, err, "delete comment")
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "comment deleted successfully"})
}

func (h *CommentHandler) writeCommentError(c *gin.Context, err error, action string) {
	switch {
	case errors.Is(err, ErrInvalidComment):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, ErrGameNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": ErrGameNotFound.Error()})
	case errors.Is(err, ErrCommentNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": ErrCommentNotFound.Error()})
	case errors.Is(err, ErrCommentUnauthorized):
		c.JSON(http.StatusUnauthorized, gin.H{"error": ErrCommentUnauthorized.Error()})
	default:
		log.Printf("%s failed: %v", action, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to " + action})
	}
}
