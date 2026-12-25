package storage

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestPrivateStorage(t *testing.T) {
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
	u, err := s.Sign(ctx, key)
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
