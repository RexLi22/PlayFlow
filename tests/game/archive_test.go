package game

import (
	"archive/zip"
	"io/fs"
	"testing"
)

func TestArchiveRules(t *testing.T) {
	file := func(name string) *zip.File {
		return &zip.File{FileHeader: zip.FileHeader{Name: name, UncompressedSize64: 1}}
	}
	entry := file("index.html")
	link := file("assets/a.js")
	link.SetMode(fs.ModeSymlink | 0777)
	huge := file("large.bin")
	huge.UncompressedSize64 = maxExpanded
	for _, tc := range []struct {
		name  string
		files []*zip.File
		valid bool
	}{
		{"单文件", []*zip.File{entry}, true},
		{"多文件", []*zip.File{entry, file("assets/demo.js"), file("styles.css"), file("img/角色.png")}, true},
		{"缺少入口", []*zip.File{file("app.js")}, false},
		{"路径越界", []*zip.File{entry, file("../app.js")}, false},
		{"反斜线", []*zip.File{entry, file("dir\\app.js")}, false},
		{"大小写重名", []*zip.File{entry, file("a.js"), file("A.js")}, false},
		{"嵌套压缩包", []*zip.File{entry, file("assets.zip")}, false},
		{"符号链接", []*zip.File{entry, link}, false},
		{"超过解压上限", []*zip.File{entry, huge}, false},
		{"超出数量限制", make([]*zip.File, maxFiles+1), false},
		{"额外网页", []*zip.File{entry, file("other.html")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := inspect(&zip.Reader{File: tc.files})
			if (err == nil) != tc.valid {
				t.Fatalf("校验结果不符: %v", err)
			}
		})
	}
}
