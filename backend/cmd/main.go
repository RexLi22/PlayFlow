package main

import (
	config2 "feed-video/internal/config"
	"feed-video/internal/db"
	"feed-video/internal/http"
	"fmt"
	"log"
	"os"
	"strconv"
)

func main() {
	err := run()
	if err != nil {
		log.Fatal(err)
	}
}

func run() error {
	configPath := os.Getenv("CONFIG_PATH")
	if configPath == "" {
		configPath = "configs/config.yaml"
	}
	//log.Fatalf 会打印日志并直接退出进程，跳过 defer,所以替换成了别的
	log.Printf("loading config from %s", configPath)
	config, err := config2.LoadConfig(configPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	port := config.Server.Port

	database, err := db.NewDB(config.Database)
	if err != nil {
		return err
	}
	defer func() {
		err = db.CloseDB(database)
		if err != nil {
			log.Printf("failed to close database: %v", err)
		}
	}()

	log.Printf(
		"MySQL connected: %s:%d/%s",
		config.Database.Host,
		config.Database.Port,
		config.Database.DBName,
	)

	r := http.SetRouter(database)
	log.Printf("API starting on :%d", port)
	//strconv.Itoa将整数（Integer）转换成字符串（String）
	addr := ":" + strconv.Itoa(port)
	err = r.Run(addr)

	if err != nil {
		return fmt.Errorf("failed to run API: %w", err)
	}
	return nil

}
