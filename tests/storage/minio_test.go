package storage

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
)

func TestRemoveRelease(t *testing.T) {
	if os.Getenv("PLAYFLOW_STORAGE_TEST") != "1" {
		t.Skip("需要独立的 MinIO 测试环境")
	}
	ctx := t.Context()
	s, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Init(ctx); err != nil {
		t.Fatal(err)
	}
	var token [16]byte
	rand.Read(token[:])
	id := hex.EncodeToString(token[:])
	prefix, zip := "releases/"+id+"/", "42/"+id+".zip"
	objects := [][2]string{{Games, prefix + "index.html"}, {Games, prefix + "assets/图.png"}, {Packages, zip}}
	for _, item := range objects {
		if err := s.Put(ctx, item[0], item[1], strings.NewReader("x"), 1, "application/octet-stream"); err != nil {
			t.Fatal(err)
		}
		defer s.Remove(ctx, item[0], item[1])
	}
	if s.RemoveRelease(ctx, 42, "releases/", zip) == nil || s.RemoveRelease(ctx, 43, prefix, zip) == nil {
		t.Fatal("不应接受范围过大的目录或不匹配的原包")
	}
	for range 2 {
		if err := s.RemoveRelease(ctx, 42, prefix, zip); err != nil {
			t.Fatal(err)
		}
	}
	for _, item := range objects {
		_, err := s.client.StatObject(ctx, item[0], item[1], minio.StatObjectOptions{})
		if minio.ToErrorResponse(err).Code != "NoSuchKey" {
			t.Fatalf("清理结果异常 %s: %v", item[1], err)
		}
	}
}

func TestSignedEntry(t *testing.T) {
	if os.Getenv("PLAYFLOW_STORAGE_TEST") != "1" {
		t.Skip("requires isolated MinIO and Nginx")
	}
	s, err := New()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err = s.Init(ctx); err != nil {
		t.Fatal(err)
	}
	key := "releases/0123456789abcdef0123456789abcdef/index.html"
	const html = "<html>ok</html>"
	if err = s.Put(ctx, Games, key, strings.NewReader(html), int64(len(html)), "text/html; charset=utf-8"); err != nil {
		t.Fatal(err)
	}
	defer s.Remove(ctx, Games, key)
	u, err := s.SignEntry(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 || string(data) != html || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox allow-scripts") {
		t.Fatalf("signed request: %d %s", resp.StatusCode, data)
	}
	u.RawQuery = ""
	for _, link := range []string{u.String(), os.Getenv("MINIO_INTERNAL_ORIGIN") + "/" + Games + "/" + key, os.Getenv("GAME_ASSET_ORIGIN") + "/game-packages/demo.zip"} {
		res, err := http.Get(link)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 && res.StatusCode != 404 {
			t.Fatalf("expected private access: %d", res.StatusCode)
		}
	}
}

// 不依赖 API、MySQL 和版本记录，直接从 Nginx 读取对象并验证入口与原包隔离。
func TestDirectAssets(t *testing.T) {
	if os.Getenv("PLAYFLOW_STORAGE_TEST") != "1" {
		t.Skip("需要独立的 MinIO 和 Nginx")
	}
	ctx := t.Context()
	s, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Init(ctx); err != nil {
		t.Fatal(err)
	}
	var token [16]byte
	rand.Read(token[:])
	id := hex.EncodeToString(token[:])
	prefix := "releases/" + id + "/"
	origin := os.Getenv("GAME_ASSET_ORIGIN")
	base := origin + "/" + Games + "/" + prefix
	const data = "playflow"
	check := func(method, link, interval string, code int, body string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, link, nil)
		if err != nil {
			t.Fatal(err)
		}
		if interval != "" {
			req.Header.Set("Range", interval)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		got, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != code || code < 300 && string(got) != body {
			t.Fatalf("%s %s 返回 %d %q，预期 %d %q", method, link, resp.StatusCode, got, code, body)
		}
	}
	put := func(bucket, key string) {
		t.Helper()
		if err := s.Put(ctx, bucket, key, strings.NewReader(data), int64(len(data)), ContentType(path.Ext(key))); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Remove(ctx, bucket, key) })
	}
	for ext := range mimeTypes {
		if ext != ".html" {
			name := "assets/file" + ext
			put(Games, prefix+name)
			check("GET", base+name+"?v=1", "", 200, data)
		}
	}
	name := "图 片.PnG"
	put(Games, prefix+name)
	link := base + url.PathEscape(name)
	check("GET", link+"?versionId=ignored", "", 200, data)
	check("HEAD", link, "", 200, "")
	check("GET", link, "bytes=1-3", 206, "lay")
	check("POST", link, "", 405, "")
	for _, invalid := range []string{"index.html?name=.js", "other.HTML", "test.zip", "path%5cname.js", "assets//file.js", "sub/%2e%2e/assets/file.js", "sub/../assets/file.js"} {
		check("GET", base+invalid, "", 403, "")
	}
	put(Games, prefix+"other.HTML")
	put(Packages, "42/"+id+".zip")
	internal := os.Getenv("MINIO_INTERNAL_ORIGIN")
	check("GET", internal+"/"+Games+"/"+prefix+"other.HTML", "", 403, "")
	check("GET", internal+"/"+Packages+"/42/"+id+".zip", "", 403, "")
	check("GET", internal+"/"+Games+"/?list-type=2", "", 403, "")
}
