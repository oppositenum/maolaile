package config

import (
	"encoding/json"
	"fmt"
	"os"
)

// Config is process configuration. Secrets stay in the JSON file, not in code.
type Config struct {
	KeyFile  string `json:"key_file"`
	Listen   string `json:"listen"`
	MySQLDSN string `json:"mysql_dsn"`
	RunDir   string `json:"run_dir"`
	APIURL   string `json:"api_url"`
}

func Load(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	cfg := Config{
		Listen: "127.0.0.1:8080",
		RunDir: "./data",
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	if cfg.MySQLDSN == "" {
		return Config{}, fmt.Errorf("config %s: mysql_dsn is required", path)
	}
	if cfg.Listen == "" {
		cfg.Listen = "127.0.0.1:8080"
	}
	if cfg.RunDir == "" {
		cfg.RunDir = "./data"
	}
	return cfg, nil
}
