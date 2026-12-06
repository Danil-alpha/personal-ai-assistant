package config

import "testing"

func TestLoad_MemoryDefaults(t *testing.T) {
	t.Setenv("LITELLM_MASTER_KEY", "test-key")
	for _, key := range []string{"EMBEDDING_DIMS", "MEMORY_ENABLED", "MEMORY_MIN_SCORE", "MEMORY_MAX_CHARS"} {
		t.Setenv(key, "")
	}
	// Некорректное значение тоже даёт значение по умолчанию.
	t.Setenv("MEMORY_TOP_K", "many")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.EmbeddingDims != 1536 || !cfg.MemoryEnabled || cfg.MemoryTopK != 5 ||
		cfg.MemoryMinScore != 0.5 || cfg.MemoryMaxChars != 500 {
		t.Fatalf("memory defaults: dims=%d enabled=%v top_k=%d min_score=%v max_chars=%d",
			cfg.EmbeddingDims, cfg.MemoryEnabled, cfg.MemoryTopK, cfg.MemoryMinScore, cfg.MemoryMaxChars)
	}
}

func TestLoad_MaxAgentSteps(t *testing.T) {
	t.Setenv("LITELLM_MASTER_KEY", "test-key")
	t.Setenv("MAX_AGENT_STEPS", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.MaxAgentSteps != 12 {
		t.Fatalf("MaxAgentSteps default = %d, want 12", cfg.MaxAgentSteps)
	}

	t.Setenv("MAX_AGENT_STEPS", "18")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.MaxAgentSteps != 18 {
		t.Fatalf("MaxAgentSteps = %d, want 18", cfg.MaxAgentSteps)
	}
}

func TestLoad_SearchURL(t *testing.T) {
	t.Setenv("LITELLM_MASTER_KEY", "test-key")
	t.Setenv("SEARXNG_URL", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SearchURL != "http://localhost:8888" {
		t.Fatalf("SearchURL default = %q", cfg.SearchURL)
	}

	t.Setenv("SEARXNG_URL", "http://searxng:8080")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SearchURL != "http://searxng:8080" {
		t.Fatalf("SearchURL = %q, want override from env", cfg.SearchURL)
	}
}

func TestLoad_MemoryFromEnv(t *testing.T) {
	t.Setenv("LITELLM_MASTER_KEY", "test-key")
	t.Setenv("EMBEDDING_DIMS", "768")
	t.Setenv("MEMORY_ENABLED", "false")
	t.Setenv("MEMORY_TOP_K", "3")
	t.Setenv("MEMORY_MIN_SCORE", "0.65")
	t.Setenv("MEMORY_MAX_CHARS", "200")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.EmbeddingDims != 768 || cfg.MemoryEnabled || cfg.MemoryTopK != 3 ||
		cfg.MemoryMinScore != 0.65 || cfg.MemoryMaxChars != 200 {
		t.Fatalf("memory config: dims=%d enabled=%v top_k=%d min_score=%v max_chars=%d",
			cfg.EmbeddingDims, cfg.MemoryEnabled, cfg.MemoryTopK, cfg.MemoryMinScore, cfg.MemoryMaxChars)
	}
}
