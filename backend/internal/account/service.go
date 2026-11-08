package account

import (
	"context"
	"encoding/hex"
	"errors"
	"feed-video/internal/auth"
	redis2 "feed-video/internal/middleware/redis"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

var (
	ErrInvalidAccount         = errors.New("invalid account")
	ErrUsernameTaken          = errors.New("username already exists")
	ErrNewUsernameRequired    = errors.New("new_username is required")
	ErrInvalidCredentials     = errors.New("invalid username or password")
	ErrLoginStateChanged      = errors.New("login state has changed")
	ErrInvalidRefreshToken    = errors.New("invalid or expired refresh token")
	ErrAuthStorageUnavailable = errors.New("authentication storage unavailable")
)

const LoginStateCacheTTL = 30 * time.Second

type AccountService struct {
	accountRepository *AccountRepo
	cache             *redis2.Client
}

func NewAccountService(repository *AccountRepo, cache *redis2.Client) *AccountService {
	return &AccountService{accountRepository: repository, cache: cache}
}

func (as *AccountService) CreateAccount(ctx context.Context, account *Account) error {
	if account == nil {
		return fmt.Errorf("%w: account is required", ErrInvalidAccount)
	}
	account.Username = strings.TrimSpace(account.Username)
	if account.Username == "" || utf8.RuneCountInString(account.Username) > 255 {
		return fmt.Errorf("%w: username must contain 1 to 255 characters", ErrInvalidAccount)
	}
	if len(account.Password) == 0 || len(account.Password) > 72 {
		return fmt.Errorf("%w: password must contain 1 to 72 bytes", ErrInvalidAccount)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(account.Password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	account.Password = string(hash)

	return as.accountRepository.CreateAccount(ctx, account)
}

// Rename 修改用户名并签发新 token；旧 token 随之失效。
func (as *AccountService) Rename(ctx context.Context, accountID uint, newUsername string) (string, error) {
	newUsername = strings.TrimSpace(newUsername)
	if newUsername == "" || utf8.RuneCountInString(newUsername) > 255 {
		return "", ErrNewUsernameRequired
	}

	token, err := auth.GenerateToken(newUsername, accountID)
	if err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	if err := as.accountRepository.RenameWithToken(ctx, accountID, newUsername, token); err != nil {
		return "", err
	}
	as.cacheAccessToken(ctx, accountID, token)
	return token, nil
}

func (as *AccountService) Login(ctx context.Context, username string, password string) (LoginResponse, error) {
	username = strings.TrimSpace(username)
	if username == "" || utf8.RuneCountInString(username) > 255 {
		return LoginResponse{}, fmt.Errorf(
			"%w: username must contain 1 to 255 characters",
			ErrInvalidAccount)
	}

	if len(password) == 0 || len(password) > 72 {
		return LoginResponse{}, fmt.Errorf(
			"%w: password must contain 1 to 72 bytes",
			ErrInvalidAccount,
		)
	}

	account, err := as.accountRepository.FindByUsername(ctx, username)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return LoginResponse{}, ErrInvalidCredentials
	}
	if err != nil {
		return LoginResponse{}, fmt.Errorf("find account: %w", err)
	}

	if err := bcrypt.CompareHashAndPassword([]byte(account.Password), []byte(password)); err != nil {
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return LoginResponse{}, ErrInvalidCredentials
		}
		return LoginResponse{}, fmt.Errorf("verify password: %w", err)
	}

	token, err := auth.GenerateToken(account.Username, account.ID)
	if err != nil {
		return LoginResponse{}, fmt.Errorf("generate token: %w", err)
	}

	refreshToken, err := auth.GenerateRefreshToken()
	if err != nil {
		return LoginResponse{}, err
	}
	refreshHash := auth.HashRefreshToken(refreshToken)
	refreshExpiresAt := time.Now().Add(auth.RefreshTokenTTL)

	if err := as.accountRepository.Login(ctx, account.ID, token, refreshHash, refreshExpiresAt); err != nil {
		return LoginResponse{}, fmt.Errorf("save login token: %w", err)
	}
	//顺序必须是 DB 成功后再写缓存。否则可能出现数据库保存失败，但缓存已经允许这个 Token 通过的情况
	as.cacheAccessToken(ctx, account.ID, token)
	if account.RefreshTokenHash != "" {
		as.deleteRefreshMapping(ctx, account.RefreshTokenHash)
	}
	as.cacheRefreshMapping(ctx, refreshHash, account.ID, auth.RefreshTokenTTL)

	return LoginResponse{
		Token:        token,
		RefreshToken: refreshToken,
		AccountID:    account.ID,
		Username:     account.Username,
	}, nil
}

func (as *AccountService) Logout(ctx context.Context, token string, accountID uint) error {
	if accountID == 0 || token == "" {
		return ErrLoginStateChanged
	}

	// 先取当前 refresh 哈希，条件登出成功后才能删对应的映射。
	account, err := as.accountRepository.FindByID(ctx, accountID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrLoginStateChanged
	}
	if err != nil {
		return fmt.Errorf("load login state: %w", err)
	}

	if err := as.accountRepository.Logout(ctx, accountID, token); err != nil {
		return fmt.Errorf("clear login state: %w", err)
	}

	if as.cache != nil {
		cacheCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		cacheErr := as.cache.Del(cacheCtx, as.cache.Key("account:%d", accountID))
		cancel()
		if cacheErr != nil {
			log.Printf("delete login cache after logout: %v", cacheErr)
		}
	}
	as.deleteRefreshMapping(ctx, account.RefreshTokenHash)
	return nil
}

func (as *AccountService) cacheAccessToken(ctx context.Context, accountID uint, token string) {
	if as.cache == nil {
		return
	}
	cacheCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	cacheErr := as.cache.SetBytes(cacheCtx, as.cache.Key("account:%d", accountID),
		[]byte(token), LoginStateCacheTTL)
	cancel()
	if cacheErr != nil {
		log.Printf("write login cache: %v", cacheErr)
	}
}

// cacheRefreshMapping 缓存 refresh 哈希 → accountID，避免每次刷新都按哈希查库。
// key 用哈希而不是原版明文 token，登出时才能按 DB 里的哈希删除，也不把明文放进 Redis。
func (as *AccountService) cacheRefreshMapping(ctx context.Context, refreshHash string, accountID uint, ttl time.Duration) {
	if as.cache == nil || refreshHash == "" || accountID == 0 || ttl <= 0 {
		return
	}
	cacheCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := as.cache.SetBytes(
		cacheCtx,
		as.cache.Key("refresh:%s", refreshHash),
		[]byte(strconv.FormatUint(uint64(accountID), 10)),
		ttl,
	); err != nil {
		log.Printf("write refresh mapping: %v", err)
	}
}

func (as *AccountService) deleteRefreshMapping(ctx context.Context, refreshHash string) {
	if as.cache == nil || refreshHash == "" {
		return
	}
	cacheCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := as.cache.Del(cacheCtx, as.cache.Key("refresh:%s", refreshHash)); err != nil {
		log.Printf("delete refresh mapping: %v", err)
	}
}

func (as *AccountService) RefreshAccessToken(ctx context.Context, refreshToken string) (LoginResponse, error) {
	if len(refreshToken) != 64 {
		return LoginResponse{}, ErrInvalidRefreshToken
	}
	if _, err := hex.DecodeString(refreshToken); err != nil {
		return LoginResponse{}, ErrInvalidRefreshToken
	}
	refreshHash := auth.HashRefreshToken(refreshToken)

	var account *Account
	if as.cache != nil {
		cacheCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		b, cacheErr := as.cache.GetBytes(cacheCtx, as.cache.Key("refresh:%s", refreshHash))
		cancel()
		if cacheErr == nil {
			if id, parseErr := strconv.ParseUint(string(b), 10, 64); parseErr == nil && id != 0 {
				acc, findErr := as.accountRepository.FindByID(ctx, uint(id))
				if findErr == nil &&
					acc.RefreshTokenHash == refreshHash &&
					acc.RefreshExpiresAt != nil &&
					time.Now().Before(*acc.RefreshExpiresAt) {
					account = acc
				}
			}
		} else if !redis2.IsMiss(cacheErr) {
			log.Printf("read refresh mapping: %v", cacheErr)
		}
	}

	if account == nil {
		acc, err := as.accountRepository.FindByRefreshTokenHash(ctx, refreshHash)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return LoginResponse{}, ErrInvalidRefreshToken
		}
		if err != nil {
			return LoginResponse{}, fmt.Errorf("%w: %v", ErrAuthStorageUnavailable, err)
		}
		if acc.RefreshExpiresAt == nil || !time.Now().Before(*acc.RefreshExpiresAt) {
			return LoginResponse{}, ErrInvalidRefreshToken
		}
		account = acc
	}

	token, err := auth.GenerateToken(account.Username, account.ID)
	if err != nil {
		return LoginResponse{}, fmt.Errorf("generate refreshed token: %w", err)
	}
	if err := as.accountRepository.UpdateAccessTokenByRefresh(ctx, account.ID, refreshHash, token); err != nil {
		if errors.Is(err, ErrInvalidRefreshToken) {
			return LoginResponse{}, ErrInvalidRefreshToken
		}
		return LoginResponse{}, fmt.Errorf("%w: %v", ErrAuthStorageUnavailable, err)
	}
	as.cacheAccessToken(ctx, account.ID, token)
	if account.RefreshExpiresAt != nil {
		as.cacheRefreshMapping(ctx, refreshHash, account.ID, time.Until(*account.RefreshExpiresAt))
	}
	return LoginResponse{
		Token:        token,
		RefreshToken: refreshToken,
		AccountID:    account.ID,
		Username:     account.Username,
	}, nil
}

// ChangePassword 校验旧密码后写入新哈希，并撤销当前登录态。
// 原版 Logout 只接收 accountID；本项目 Logout 需要当前 token，且空 token 视为已失效，
// 因此这里只在存在当前 token 时调用，语义仍是“改密后强制退出”。
func (as *AccountService) ChangePassword(ctx context.Context, username, oldPassword, newPassword string) error {
	account, err := as.accountRepository.FindByUsername(ctx, username)
	if err != nil {
		return err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(account.Password), []byte(oldPassword)); err != nil {
		return err
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := as.accountRepository.ChangePassword(ctx, account.ID, string(passwordHash)); err != nil {
		return err
	}
	if account.Token != "" {
		return as.Logout(ctx, account.Token, account.ID)
	}
	as.deleteRefreshMapping(ctx, account.RefreshTokenHash)
	return nil
}

func (as *AccountService) FindByID(ctx context.Context, id uint) (*Account, error) {
	return as.accountRepository.FindByID(ctx, id)
}

func (as *AccountService) FindByUsername(ctx context.Context, username string) (*Account, error) {
	return as.accountRepository.FindByUsername(ctx, username)
}

func (as *AccountService) UpdateAvatar(ctx context.Context, accountID uint, avatarURL string) error {
	return as.accountRepository.UpdateAvatar(ctx, accountID, avatarURL)
}

func (as *AccountService) UpdateProfile(ctx context.Context, accountID uint, req *UpdateProfileRequest) error {
	updates := map[string]interface{}{}
	if req.Bio != "" {
		updates["bio"] = strings.TrimSpace(req.Bio)
	}
	if req.AvatarURL != "" {
		updates["avatar_url"] = strings.TrimSpace(req.AvatarURL)
	}
	if len(updates) == 0 {
		return errors.New("nothing to update")
	}
	return as.accountRepository.UpdateFields(ctx, accountID, updates)
}
