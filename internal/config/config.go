package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	MaxAgentSteps        int
	DatabaseURL          string
	LiteLLMURL           string
	LiteLLMMasterKey     string
	SearchURL            string // базовый URL локального SearXNG для инструментов web_search
	GitHubToken          string
	GitHubAPIURL         string
	DefaultModel         string
	FastModel            string
	EmbeddingModel       string
	EmbeddingDims        int
	MemoryEnabled        bool
	MemoryTopK           int
	MemoryMinScore       float32
	MemoryMaxChars       int
	SummaryEnabled       bool
	SummaryAfterMessages int
	SummaryKeepRecent    int
	SummaryMaxChars      int
	ShellSandboxImage    string
	ShellTimeoutSec      int
	TelegramBotToken     string
	TelegramAllowedUsers []string
	MCPServerName        string
	MCPServerCommand     string
	MCPServerArgs        []string
}

func Load() (*Config, error) {
	_ = godotenv.Load()

	var mcpArgs []string
	if rawArgs := strings.TrimSpace(os.Getenv("MCP_SERVER_ARGS")); rawArgs != "" {
		mcpArgs = strings.Fields(rawArgs)
	}

	cfg := &Config{
		MaxAgentSteps:        getEnvInt("MAX_AGENT_STEPS", 12),
		DatabaseURL:          os.Getenv("DATABASE_URL"),
		LiteLLMURL:           getEnvOrDefault("LITELLM_URL", "http://localhost:4000"),
		SearchURL:            getEnvOrDefault("SEARXNG_URL", "http://localhost:8888"),
		GitHubToken:          os.Getenv("GITHUB_TOKEN"),
		GitHubAPIURL:         getEnvOrDefault("GITHUB_API_URL", "https://api.github.com"),
		LiteLLMMasterKey:     os.Getenv("LITELLM_MASTER_KEY"),
		DefaultModel:         getEnvOrDefault("DEFAULT_MODEL", "default-chat"),
		FastModel:            getEnvOrDefault("FAST_MODEL", "fast-helper"),
		EmbeddingModel:       getEnvOrDefault("EMBEDDING_MODEL", "default-embedding"),
		EmbeddingDims:        getEnvInt("EMBEDDING_DIMS", 1536),
		MemoryEnabled:        getEnvBool("MEMORY_ENABLED", true),
		MemoryTopK:           getEnvInt("MEMORY_TOP_K", 5),
		MemoryMinScore:       getEnvFloat("MEMORY_MIN_SCORE", 0.5),
		MemoryMaxChars:       getEnvInt("MEMORY_MAX_CHARS", 500),
		SummaryEnabled:       getEnvBool("SUMMARY_ENABLED", true),
		SummaryAfterMessages: getEnvInt("SUMMARY_AFTER_MESSAGES", 30),
		SummaryKeepRecent:    getEnvInt("SUMMARY_KEEP_RECENT", 10),
		SummaryMaxChars:      getEnvInt("SUMMARY_MAX_CHARS", 2000),
		ShellSandboxImage:    os.Getenv("SHELL_SANDBOX_IMAGE"),
		ShellTimeoutSec:      getEnvInt("SHELL_TIMEOUT_SEC", 15),
		TelegramBotToken:     os.Getenv("TELEGRAM_BOT_TOKEN"),
		TelegramAllowedUsers: splitList(os.Getenv("TELEGRAM_ALLOWED_USERS")),
		MCPServerName:        getEnvOrDefault("MCP_SERVER_NAME", "default"),
		MCPServerCommand:     os.Getenv("MCP_SERVER_COMMAND"),
		MCPServerArgs:        mcpArgs,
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

// getEnvInt возвращает fallback, если переменная не задана или не целое число.
func getEnvInt(key string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil {
		return fallback
	}
	return n
}

func getEnvFloat(key string, fallback float32) float32 {
	v, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(key)), 32)
	if err != nil {
		return fallback
	}
	return float32(v)
}

func getEnvBool(key string, fallback bool) bool {
	v, err := strconv.ParseBool(strings.TrimSpace(os.Getenv(key)))
	if err != nil {
		return fallback
	}
	return v
}

// splitList разбирает список, разделённый запятыми или пробелами, отбрасывая пустые элементы.
func splitList(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == ';'
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}
