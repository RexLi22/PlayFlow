package game

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

type uploadStub struct{ data []byte }

func (s *uploadStub) Upload(_ context.Context, author uint, r io.Reader, n int64) (*GameVersion, error) {
	data, err := io.ReadAll(r)
	s.data = data
	return &GameVersion{ID: 3, Status: Uploaded, AuthorID: author, FileSize: n}, err
}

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
		{"demo.ZIP", http.StatusAccepted},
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
			stub := &uploadStub{}
			NewGameHandler(nil, stub).UploadGame(c)
			if rec.Code != tc.status {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			if rec.Code != http.StatusAccepted {
				return
			}
			var result GameVersion
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.ID != 3 || result.Status != Uploaded || result.FileSize != int64(archive.Len()) {
				t.Fatal(result)
			}
			if !bytes.Equal(stub.data, archive.Bytes()) {
				t.Fatal("stored package differs from uploaded bytes")
			}
		})
	}
}
