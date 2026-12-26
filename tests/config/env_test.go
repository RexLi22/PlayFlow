package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadEnv(t *testing.T) {
	root := t.TempDir()
	backend := filepath.Join(root, "backend")
	if err := os.Mkdir(backend, 0700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		"backend/go.mod": "module playflow",
		"backend/.env":   "PLAYFLOW_TEST_SOURCE=old",
		".env":           "PLAYFLOW_TEST_SOURCE=root\nPLAYFLOW_TEST_OVERRIDE=file",
	} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	for name, dir := range map[string]string{"root": root, "backend": backend} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(dir)
			t.Setenv("PLAYFLOW_TEST_OVERRIDE", "process")
			// 让测试结束后恢复原环境，同时模拟调用方未设置该变量。
			t.Setenv("PLAYFLOW_TEST_SOURCE", "")
			if err := os.Unsetenv("PLAYFLOW_TEST_SOURCE"); err != nil {
				t.Fatal(err)
			}
			if err := LoadEnv(); err != nil {
				t.Fatal(err)
			}
			if os.Getenv("PLAYFLOW_TEST_SOURCE") != "root" || os.Getenv("PLAYFLOW_TEST_OVERRIDE") != "process" {
				t.Fatal("应使用根目录配置，且进程环境变量优先")
			}
		})
	}
}

func TestLoadEnvWithoutFile(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := LoadEnv(); err != nil {
		t.Fatalf("容器注入配置时允许没有 .env 文件: %v", err)
	}
}
