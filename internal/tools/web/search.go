// Package web содержит инструменты доступа к интернету: web_search через локальный
// SearXNG (метапоиск без API-ключей) и fetch_url для чтения страниц.
package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"personal-ai-assistant/internal/gateway"
)

// Config — общие настройки веб-инструментов.
type Config struct {
	// SearchURL — базовый URL SearXNG, например http://localhost:8888.
	SearchURL string
	// Timeout — ограничение на один HTTP-запрос.
	Timeout time.Duration
	// MaxResults — сколько результатов отдаёт web_search по умолчанию.
	MaxResults int
	// SnippetRunes — максимально длинный анонс результата поиска.
	SnippetRunes int
	// FetchMaxBytes — сколько байтов страницы разрешено скачать.
	FetchMaxBytes int64
	// FetchMaxChars — сколько символов текста страницы возвращается модели.
	FetchMaxChars int
	// AllowPrivateNetworks отключает запрет на локальные и приватные адреса.
	// Только для тестов с httptest.Server: в production запросы к приватным
	// сетям через fetch_url запрещены (защита от SSRF).
	AllowPrivateNetworks bool
}

func (c Config) withDefaults() Config {
	if strings.TrimSpace(c.SearchURL) == "" {
		c.SearchURL = "http://localhost:8888"
	}
	if c.Timeout <= 0 {
		c.Timeout = 12 * time.Second
	}
	if c.MaxResults <= 0 {
		c.MaxResults = 5
	}
	if c.SnippetRunes <= 0 {
		c.SnippetRunes = 300
	}
	if c.FetchMaxBytes <= 0 {
		c.FetchMaxBytes = 1024 * 1024
	}
	if c.FetchMaxChars <= 0 {
		c.FetchMaxChars = 12_000
	}
	return c
}

const (
	maxSearchResults  = 10
	maxFetchChars     = 50_000
	maxRedirects      = 5
	maxRedirectsError = "stopped after 5 redirects"
)

// errPrivateNetwork — обращение к локальному или приватному адресу через fetch_url.
var errPrivateNetwork = errors.New("access to local or private network addresses is not allowed")

func newUserAgent() string {
	return "personal-ai-assistant/1.0"
}

// Search — инструмент web_search: запрос к SearXNG в формате json.
type Search struct {
	cfg    Config
	client *http.Client
}

// NewSearch создаёт инструмент web_search.
func NewSearch(cfg Config) *Search {
	cfg = cfg.withDefaults()
	return &Search{
		cfg: cfg,
		client: &http.Client{
			Timeout: cfg.Timeout,
		},
	}
}

func (t *Search) Name() string {
	return "web_search"
}

func (t *Search) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "web_search",
			Description: "Search the web through the local SearXNG metasearch engine. Returns up to max_results entries with title, URL and a short snippet. Use fetch_url to read a result page in full. No API key is required; SearXNG must be running (docker compose up -d searxng).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Search query. Be specific; use the language of the expected sources.",
					},
					"max_results": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"maximum":     maxSearchResults,
						"description": "Maximum number of results to return (default 5).",
					},
					"language": map[string]any{
						"type":        "string",
						"description": "Search language as a locale, e.g. \"ru-RU\", \"en-US\" or \"auto\" (default).",
					},
				},
				"required": []string{"query"},
			},
		},
	}
}

type searchArgs struct {
	Query      string `json:"query"`
	MaxResults int    `json:"max_results"`
	Language   string `json:"language"`
}

type searchResponse struct {
	Results []struct {
		Title   string `json:"title"`
		URL     string `json:"url"`
		Content string `json:"content"`
		Engine  string `json:"engine"`
	} `json:"results"`
	UnresponsiveEngines [][]string `json:"unresponsive_engines"`
}

func (t *Search) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var args searchArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("parse arguments: %w", err)
		}
	}
	args.Query = strings.TrimSpace(args.Query)
	if args.Query == "" {
		return "", fmt.Errorf("query is required")
	}
	limit := args.MaxResults
	if limit <= 0 {
		limit = t.cfg.MaxResults
	}
	if limit > maxSearchResults {
		limit = maxSearchResults
	}
	args.Language = strings.TrimSpace(args.Language)
	if args.Language == "" {
		args.Language = "auto"
	}

	params := url.Values{}
	params.Set("q", args.Query)
	params.Set("format", "json")
	params.Set("language", args.Language)
	params.Set("safesearch", "1")

	endpoint := strings.TrimRight(t.cfg.SearchURL, "/") + "/search?" + params.Encode()
	body, err := getJSON(ctx, t.client, endpoint)
	if err != nil {
		return "", fmt.Errorf("web search via SearXNG at %s: %w", t.cfg.SearchURL, err)
	}

	var resp searchResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("decode SearXNG response: %w", err)
	}

	var out strings.Builder
	fmt.Fprintf(&out, "Search results for %q:\n", args.Query)
	seen := make(map[string]struct{})
	shown := 0
	for _, item := range resp.Results {
		item.URL = strings.TrimSpace(item.URL)
		if item.URL == "" {
			continue
		}
		if _, dup := seen[item.URL]; dup {
			continue
		}
		seen[item.URL] = struct{}{}
		shown++
		fmt.Fprintf(&out, "%d. %s\n   %s\n   %s\n", shown, strings.TrimSpace(item.Title), item.URL, truncateRunes(strings.TrimSpace(item.Content), t.cfg.SnippetRunes))
		if shown >= limit {
			break
		}
	}
	if shown == 0 {
		if len(resp.UnresponsiveEngines) > 0 {
			reasons := make([]string, 0, len(resp.UnresponsiveEngines))
			for _, engine := range resp.UnresponsiveEngines {
				if len(engine) > 1 {
					reasons = append(reasons, engine[0]+" ("+engine[1]+")")
					continue
				}
				if len(engine) == 1 {
					reasons = append(reasons, engine[0])
				}
			}
			return fmt.Sprintf("No results found: none of the search engines responded (unresponsive: %s).", strings.Join(reasons, ", ")), nil
		}
		return "No results found.", nil
	}
	return strings.TrimRight(out.String(), "\n"), nil
}

// getJSON выполняет GET и возвращает тело при статусе 200.
func getJSON(ctx context.Context, client *http.Client, endpoint string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", newUserAgent())

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		if resp.StatusCode == http.StatusForbidden {
			return nil, fmt.Errorf("status %d (is the json format enabled in searxng/settings.yml?): %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		return nil, fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
}

func truncateRunes(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max]) + "…"
}
