package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

const (
	Packages = "game-packages"
	Games    = "games"
	EntryTTL = 5 * time.Minute
)

type Store struct {
	client *minio.Client
	signer *minio.Client
}

func New() (*Store, error) {
	key, secret := os.Getenv("MINIO_ROOT_USER"), os.Getenv("MINIO_ROOT_PASSWORD")
	if key == "" || secret == "" {
		return nil, errors.New("missing MinIO credentials")
	}
	create := func(origin string) (*minio.Client, error) {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, errors.New("invalid MinIO or game asset origin")
		}
		return minio.New(u.Host, &minio.Options{Creds: credentials.NewStaticV4(key, secret, ""), Secure: u.Scheme == "https", Region: "us-east-1", BucketLookup: minio.BucketLookupPath})
	}
	internal, err := create(os.Getenv("MINIO_INTERNAL_ORIGIN"))
	if err != nil {
		return nil, err
	}
	public, err := create(os.Getenv("GAME_ASSET_ORIGIN"))
	if err != nil {
		return nil, err
	}
	return &Store{client: internal, signer: public}, nil
}

// 原包桶保持私有。游戏桶只允许匿名读取配套文件，入口仍需签名。
func (s *Store) Init(ctx context.Context) error {
	for _, bucket := range []string{Packages, Games} {
		ok, err := s.client.BucketExists(ctx, bucket)
		if err != nil {
			return err
		}
		if !ok {
			if err := s.client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil && minio.ToErrorResponse(err).Code != "BucketAlreadyOwnedByYou" {
				return err
			}
		}
		policy, err := s.client.GetBucketPolicy(ctx, bucket)
		if err != nil {
			return err
		}
		if bucket == Games {
			if err := s.initAssetPolicy(ctx, policy); err != nil {
				return err
			}
			continue
		}
		if policy != "" {
			return fmt.Errorf("expected private bucket without anonymous access policy: %s", bucket)
		}
	}
	return nil
}
func (s *Store) Put(ctx context.Context, bucket, key string, r io.Reader, size int64, contentType string) error {
	info, err := s.client.PutObject(ctx, bucket, key, r, size, minio.PutObjectOptions{ContentType: contentType})
	if err == nil && info.Size != size {
		return io.ErrShortWrite
	}
	return err
}
func (s *Store) OpenPackage(ctx context.Context, key string) (io.ReadCloser, error) {
	return s.client.GetObject(ctx, Packages, key, minio.GetObjectOptions{})
}
func (s *Store) Remove(ctx context.Context, bucket, key string) error {
	return s.client.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{})
}

var releasePrefix = regexp.MustCompile("^releases/[0-9a-f]{32}/$")

func ValidReleasePrefix(prefix string) bool {
	return releasePrefix.MatchString(prefix)
}

// 目录与原包必须对应同一次上传，拒绝空前缀、上级目录和不匹配的原包。
func (s *Store) RemoveRelease(ctx context.Context, authorID uint, prefix, packageKey string) error {
	if !ValidReleasePrefix(prefix) || packageKey != fmt.Sprintf("%d/%s.zip", authorID, path.Base(prefix)) {
		return errors.New("invalid release or package path")
	}
	var objects []minio.ObjectInfo
	for obj := range s.client.ListObjectsIter(ctx, Games, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if obj.Err != nil {
			return obj.Err
		}
		objects = append(objects, minio.ObjectInfo{Key: obj.Key})
	}
	results, err := s.client.RemoveObjectsWithIter(ctx, Games, slices.Values(objects), minio.RemoveObjectsOptions{})
	if err != nil {
		return err
	}
	for result := range results {
		if result.Err != nil {
			return result.Err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.Remove(ctx, Packages, packageKey)
}

func (s *Store) SignEntry(ctx context.Context, key string) (*url.URL, error) {
	dir, file := path.Split(key)
	if !ValidReleasePrefix(dir) || file != "index.html" {
		return nil, errors.New("invalid resource path")
	}
	return s.signer.PresignedGetObject(ctx, Games, key, EntryTTL, nil)
}
