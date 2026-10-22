package account

import (
	"context"
	"errors"
	"feed-video/internal/auth"
	redis2 "feed-video/internal/middleware/redis"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

var (
	ErrInvalidAccount     = errors.New("invalid account")
	ErrUsernameTaken      = errors.New("username already exists")
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrLoginStateChanged  = errors.New("login state has changed")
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

	if err := as.accountRepository.Login(ctx, account.ID, token); err != nil {
		return LoginResponse{}, fmt.Errorf("save login token: %w", err)
	}
	//顺序必须是 DB 成功后再写缓存。否则可能出现数据库保存失败，但缓存已经允许这个 Token 通过的情况
	if as.cache != nil {
		cacheCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		cacheErr := as.cache.SetBytes(cacheCtx,
			as.cache.Key("account:%d", account.ID),
			[]byte(token),
			LoginStateCacheTTL)
		cancel()

		if cacheErr != nil {
			log.Printf("write login cache: %v", cacheErr)
		}
	}

	return LoginResponse{
		Token:     token,
		AccountID: account.ID,
		Username:  account.Username,
	}, nil
}

func (as *AccountService) Logout(ctx context.Context, token string, accountID uint) error {
	if accountID == 0 || token == "" {
		return ErrLoginStateChanged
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
	return nil
}
