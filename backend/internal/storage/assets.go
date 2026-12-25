package storage

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"

	"github.com/minio/minio-go/v7/pkg/policy"
	"github.com/minio/minio-go/v7/pkg/set"
)

var mimeTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".css": "text/css", ".js": "text/javascript", ".mjs": "text/javascript",
	".json": "application/json", ".wasm": "application/wasm", ".bin": "application/octet-stream",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".avif": "image/avif", ".gif": "image/gif", ".ico": "image/x-icon",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg", ".m4a": "audio/mp4", ".webm": "video/webm",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".txt": "text/plain",
}

func ContentType(ext string) string {
	return mimeTypes[strings.ToLower(ext)]
}

// 对象名区分大小写。兼容现有游戏里的 .PNG、.Js 等写法，保留原文件路径。
func addSuffixes(resources set.StringSet, prefix, suffix string) {
	if suffix == "" {
		resources.Add(prefix)
		return
	}
	first := suffix[:1]
	addSuffixes(resources, prefix+first, suffix[1:])
	if upper := strings.ToUpper(first); upper != first {
		addSuffixes(resources, prefix+upper, suffix[1:])
	}
}

func assetPolicy() policy.BucketAccessPolicy {
	files := set.NewStringSet()
	for ext := range mimeTypes {
		if ext != ".html" {
			addSuffixes(files, "arn:aws:s3:::"+Games+"/releases/*/*", ext)
		}
	}
	return policy.BucketAccessPolicy{
		Version: "2012-10-17",
		Statements: []policy.Statement{{
			Sid: "ReadGameAssets", Effect: "Allow",
			Principal: policy.User{AWS: set.StringSet{"*": {}}},
			Actions:   set.StringSet{"s3:GetObject": {}}, Resources: files,
		}},
	}
}

// 只在空策略上初始化，拒绝覆盖管理员配置或放行意外的匿名权限。
func (s *Store) initAssetPolicy(ctx context.Context, existing string) error {
	want := assetPolicy()
	if existing != "" {
		var got policy.BucketAccessPolicy
		if err := json.Unmarshal([]byte(existing), &got); err != nil {
			return err
		}
		if !reflect.DeepEqual(got, want) {
			return errors.New("unexpected games bucket policy")
		}
		return nil
	}
	data, err := json.Marshal(want)
	if err != nil {
		return err
	}
	return s.client.SetBucketPolicy(ctx, Games, string(data))
}
