package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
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

// Both buckets are private. The signer uses the public proxy host, never the internal endpoint.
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
func (s *Store) Sign(ctx context.Context, key string) (*url.URL, error) {
	if !strings.HasPrefix(key, "releases/") || strings.Contains(key, "..") {
		return nil, errors.New("invalid resource path")
	}
	return s.signer.PresignedGetObject(ctx, Games, key, EntryTTL, nil)
}
