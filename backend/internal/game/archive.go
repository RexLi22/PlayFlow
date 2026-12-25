package game

import (
	"archive/zip"
	"context"

	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"playflow/internal/storage"
	"strings"
	"unicode/utf8"
)

type invalidPackage string

func (e invalidPackage) Error() string { return string(e) }

const (
	maxFiles    = 2000
	maxExpanded = 500 << 20
)

var mimeTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".css": "text/css", ".js": "text/javascript", ".mjs": "text/javascript",
	".json": "application/json", ".wasm": "application/wasm", ".bin": "application/octet-stream",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".avif": "image/avif", ".gif": "image/gif", ".ico": "image/x-icon",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg", ".m4a": "audio/mp4", ".webm": "video/webm",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".txt": "text/plain",
}

func inspect(z *zip.Reader) error {
	if len(z.File) > maxFiles {
		return invalidPackage("too many ZIP entries")
	}
	seen := map[string]bool{}
	var total uint64
	entry := false
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		if !fs.ValidPath(name) || name == "." || len(name) > 512 || strings.ContainsAny(name, "\\:?#%\x00\r\n") || strings.Count(name, "/") > 10 || !utf8.ValidString(name) || f.NonUTF8 {
			return invalidPackage("invalid ZIP path or directory depth")
		}
		id := strings.ToLower(name)
		if seen[id] {
			return invalidPackage("duplicate ZIP path")
		}
		seen[id] = true
		if f.Flags&1 != 0 || f.Mode()&fs.ModeSymlink != 0 {
			return invalidPackage("encrypted entries and links are not supported")
		}
		if f.FileInfo().IsDir() {
			continue
		}
		ext := strings.ToLower(path.Ext(name))
		if !f.Mode().IsRegular() || mimeTypes[ext] == "" || (ext == ".html" && name != "index.html") {
			return invalidPackage("unsupported resource type or extra HTML file")
		}
		if f.UncompressedSize64 > maxExpanded-total {
			return invalidPackage("expanded game exceeds 500 MiB")
		}
		total += f.UncompressedSize64
		if name == "index.html" && f.UncompressedSize64 > 0 {
			entry = true
		}
	}
	if !entry {
		return invalidPackage("expected nonempty index.html at archive root")
	}
	return nil
}

type objectStore interface {
	Put(context.Context, string, string, io.Reader, int64, string) error
	OpenPackage(context.Context, string) (io.ReadCloser, error)
	Remove(context.Context, string, string) error
}

func unpack(ctx context.Context, store objectStore, v *GameVersion) error {
	src, err := store.OpenPackage(ctx, v.PackageKey)
	if err != nil {
		return err
	}
	defer src.Close()
	zipFile, err := os.CreateTemp("", "playflow-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(zipFile.Name())
	defer zipFile.Close()
	size, err := io.Copy(zipFile, io.LimitReader(src, MaxGameSize+1))
	if err != nil {
		return err
	}
	if size != v.FileSize || size > MaxGameSize {
		return invalidPackage("unexpected archive size")
	}
	z, err := zip.NewReader(zipFile, size)
	if err != nil {
		return invalidPackage("invalid ZIP archive")
	}
	if err := inspect(z); err != nil {
		return err
	}
	// 不把压缩包内的路径拼到本机目录。逐个读到文件末尾，校验通过后再写入对象存储。
	temp, err := os.CreateTemp("", "playflow-file-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	remaining := int64(maxExpanded)
	for _, f := range z.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := temp.Truncate(0); err != nil {
			return err
		}
		if _, err := temp.Seek(0, 0); err != nil {
			return err
		}
		r, err := f.Open()
		if err != nil {
			return invalidPackage("unreadable ZIP entry")
		}
		n, err := io.Copy(temp, io.LimitReader(r, remaining+1))
		r.Close()
		if err != nil || n > remaining || uint64(n) != f.UncompressedSize64 {
			return invalidPackage("invalid ZIP entry size or checksum")
		}
		remaining -= n
		if _, err := temp.Seek(0, 0); err != nil {
			return err
		}
		if err := store.Put(ctx, storage.Games, v.ResourcePrefix+f.Name, temp, n, mimeTypes[strings.ToLower(path.Ext(f.Name))]); err != nil {
			return fmt.Errorf("store game resource: %w", err)
		}
	}
	return nil
}
