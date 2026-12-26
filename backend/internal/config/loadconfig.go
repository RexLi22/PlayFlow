package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/joho/godotenv"
	"gopkg.in/yaml.v3"
)

type Config struct {
	Server   ServerConfig   `yaml:"server"`
	Database DatabaseConfig `yaml:"database"`
	Redis    RedisConfig    `yaml:"redis"`
	RabbitMQ RabbitMQConfig `yaml:"rabbitmq"`
	Feed     FeedConfig     `yaml:"feed"`

	ObservabilityConfig ObservabilityConfig `yaml:"observability"`
}

type FeedConfig struct {
	FanoutThreshold int64 `yaml:"fanout_threshold"`
}

type ObservabilityConfig struct {
	Pprof PprofConfig `yaml:"pprof"`
}

type PprofConfig struct {
	Enabled    bool   `yaml:"enabled"`
	ApiAddr    string `yaml:"api_addr"`
	WorkerAddr string `yaml:"worker_addr"`
}

type ServerConfig struct {
	Port int `yaml:"port"`
}

type DatabaseConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
	DBName   string `yaml:"dbname"`
}

type RedisConfig struct {
	Enabled  bool   `yaml:"enabled"`
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
}

type RabbitMQConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// LoadEnv 供各命令共用。go -C backend 从 Go 模块目录启动，容器则由 Compose 注入环境变量。
func LoadEnv() error {
	path := ".env"
	if _, err := os.Stat("go.mod"); err == nil {
		path = "../.env"
	}
	if err := godotenv.Load(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("load %s: %w", path, err)
	}
	return nil
}

func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}

	var config Config
	err = yaml.Unmarshal(data, &config)
	if err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	if value := os.Getenv("SERVER_PORT"); value != "" {
		//strconv.Atoi将字符串（String）转换为整数（Integer）
		port, err := strconv.Atoi(value)
		if err != nil {
			return Config{}, fmt.Errorf("parse SERVER_PORT %q: %w", value, err)
		}
		config.Server.Port = port
	}
	if config.Server.Port < 1 || config.Server.Port > 65535 {
		return Config{}, fmt.Errorf("server.port must be between 1 and 65535, got %d", config.Server.Port)
	}

	if config.Database.Host == "" || config.Database.User == "" || config.Database.DBName == "" {
		return Config{}, fmt.Errorf("database.host, database.user and database.dbname are required")
	}

	if config.Database.Port < 1 || config.Database.Port > 65535 {
		return Config{}, fmt.Errorf("database.port must be between 1 and 65535, got %d", config.Database.Port)
	}

	if config.Redis.Enabled {
		if config.Redis.Host == "" {
			return Config{}, fmt.Errorf("redis.host is required when redis is enabled")
		}
		if config.Redis.Port < 1 || config.Redis.Port > 65535 {
			return Config{}, fmt.Errorf(
				"redis.port must be between 1 and 65535, got %d",
				config.Redis.Port,
			)
		}
		if config.Redis.DB < 0 {
			return Config{}, fmt.Errorf("redis.db must not be negative")

		}
	}

	if config.RabbitMQ.Host == "" || config.RabbitMQ.Username == "" {
		return Config{}, fmt.Errorf("rabbitmq.host and rabbitmq.username are required")
	}
	if config.RabbitMQ.Port < 1 || config.RabbitMQ.Port > 65535 {
		return Config{}, fmt.Errorf(
			"rabbitmq.port must be between 1 and 65535, got %d",
			config.RabbitMQ.Port,
		)
	}

	if config.Feed.FanoutThreshold <= 0 {
		return Config{}, fmt.Errorf("feed.fanout_threshold must be positive")
	}

	return config, nil
}
