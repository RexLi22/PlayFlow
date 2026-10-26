package account

import (
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
)

type AccountHandler struct {
	accountService *AccountService
}

func NewAccountHandler(accountService *AccountService) *AccountHandler {
	return &AccountHandler{accountService: accountService}
}

// Handler 负责把不同失败转换成 HTTP 响应

func (h *AccountHandler) CreateAccount(c *gin.Context) {
	var req CreateAccountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON request"})
		return
	}

	account := &Account{Username: req.Username, Password: req.Password}

	if err := h.accountService.CreateAccount(c.Request.Context(), account); err != nil {
		switch {
		case errors.Is(err, ErrInvalidAccount):
			c.JSON(http.StatusBadRequest, gin.H{
				"error": err.Error(),
			})
		case errors.Is(err, ErrUsernameTaken):
			c.JSON(http.StatusConflict, gin.H{
				"error": ErrUsernameTaken.Error(),
			})
		default:
			log.Printf("create account failed: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "internal server error",
			})
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "account created"})
}

func (h *AccountHandler) Login(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid JSON request",
		})
		return
	}

	response, err := h.accountService.Login(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidAccount):
			c.JSON(http.StatusBadRequest, gin.H{
				"error": err.Error(),
			})
		case errors.Is(err, ErrInvalidCredentials):
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": ErrInvalidCredentials.Error(),
			})
		default:
			log.Printf("login failed: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "internal server error",
			})
		}
		return
	}

	c.JSON(http.StatusOK, response)
}

func (h *AccountHandler) Logout(c *gin.Context) {
	accountID := c.GetUint("accountID")
	tokenString := c.GetString("accessToken")
	if accountID == 0 || tokenString == "" {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "missing authenticated identity",
		})
		return
	}

	if err := h.accountService.Logout(c.Request.Context(), tokenString, accountID); err != nil {
		switch {
		case errors.Is(err, ErrLoginStateChanged):
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "token has been revoked",
			})
		default:
			log.Printf("logout failed: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "internal server error",
			})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "account logged out"})
}

func (h *AccountHandler) Refresh(c *gin.Context) {
	var req RefreshRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid refresh request"})
		return
	}

	response, err := h.accountService.RefreshAccessToken(c.Request.Context(), req.RefreshToken)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidRefreshToken):
			c.JSON(http.StatusUnauthorized, gin.H{"error": ErrInvalidRefreshToken.Error()})
		case errors.Is(err, ErrAuthStorageUnavailable):
			log.Printf("refresh storage failed: %v", err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "authentication storage unavailable"})
		default:
			log.Printf("refresh failed: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
		}
		return
	}
	c.JSON(http.StatusOK, response)
}
