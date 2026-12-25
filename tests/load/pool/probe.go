// 只通过 go build -overlay 编入压测 API，正常构建不含采样服务。
package db

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"gorm.io/gorm"
)

func ObservePool(database *gorm.DB) error {
	pool, err := database.DB()
	if err != nil {
		return err
	}
	group := os.Getenv("PLAYFLOW_POOL_GROUP")
	switch group {
	case "A":
		// 保留标准库默认配置。
	case "B":
		pool.SetMaxIdleConns(32)
	case "C":
		if err := ConfigureAPIPool(database); err != nil {
			return err
		}
	default:
		return fmt.Errorf("未知连接池实验组 %q", group)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:18766")
	if err != nil {
		return err
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct {
			Group string
			Stats any
		}{group, pool.Stats()})
	})
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 2 * time.Second}
	go server.Serve(listener)
	return nil
}
