package config

import (
	"fmt"
	"os"
	"strconv"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server   ServerConfig   `yaml:"server"`
	Database DatabaseConfig `yaml:"database"`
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

	return config, nil
}
