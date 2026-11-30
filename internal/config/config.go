package config

import (
	"fmt"
	"os"

	"github.com/joho/godotenv"
)

type Config struct {
	DatabaseURL      string
	LiteLLMURL       string
	LiteLLMMasterKey string
	DefaultModel     string
	FastModel        string
	EmbeddingModel   string
}

func Load() (*Config, error) {
	_ = godotenv.Load()

	cfg := &Config{
		DatabaseURL:      os.Getenv("DATABASE_URL"),
		LiteLLMURL:       getEnvOrDefault("LITELLM_URL", "http://localhost:4000"),
		LiteLLMMasterKey: os.Getenv("LITELLM_MASTER_KEY"),
		DefaultModel:     getEnvOrDefault("DEFAULT_MODEL", "default-chat"),
		FastModel:        getEnvOrDefault("FAST_MODEL", "fast-helper"),
		EmbeddingModel:   getEnvOrDefault("EMBEDDING_MODEL", "default-embedding"),
	}

	if cfg.LiteLLMMasterKey == "" {
		return nil, fmt.Errorf("LITELLM_MASTER_KEY не задан")
	}
	return cfg, nil
}

func getEnvOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
