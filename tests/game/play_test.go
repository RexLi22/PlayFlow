package game

import "testing"

func TestAssetGate(t *testing.T) {
	const base = "/games/releases/0123456789abcdef0123456789abcdef/"
	for _, value := range []string{"index.html", "other.HTML", "../file.js", "sub/%2e%2e/file.js", "test.zip", "index.html?name=.js", "path%5cname.js", "a//b.js"} {
		if _, _, ok := publicAsset(base + value); ok {
			t.Errorf("不应公开 %s", value)
		}
	}
	key, prefix, ok := publicAsset(base + "assets/%E5%9B%BE.png?version=1")
	if !ok || key != prefix+"assets/图.png" {
		t.Fatalf("静态资源路径异常 %q", key)
	}
}
