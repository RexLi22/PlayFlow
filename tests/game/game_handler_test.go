package game

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestUploadGame(t *testing.T) {
	t.Chdir(t.TempDir())
	var archive bytes.Buffer
	w := zip.NewWriter(&archive)
	if _, err := w.Create("index.html"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		status int
	}{
		{"demo.ZIP", http.StatusOK},
		{"demo.zip.txt", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			part, err := form.CreateFormFile("file", tc.name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write(archive.Bytes()); err != nil {
				t.Fatal(err)
			}
			if err := form.Close(); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/game/uploadGame", &body)
			c.Request.Header.Set("Content-Type", form.FormDataContentType())
			c.Set("accountID", uint(7))
			NewGameHandler(nil).UploadGame(c)
			if rec.Code != tc.status {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			if rec.Code != http.StatusOK {
				return
			}
			var result map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			const prefix = "http://example.com/static/"
			url := result["game_url"]
			if url != result["url"] || !strings.HasPrefix(url, prefix+"games/7/") || !strings.HasSuffix(url, ".zip") {
				t.Fatalf("unexpected game URL: %v", result)
			}
			data, err := os.ReadFile(filepath.Join(UploadRoot, strings.TrimPrefix(url, prefix)))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(data, archive.Bytes()) {
				t.Fatal("stored package differs from uploaded bytes")
			}
		})
	}
}
