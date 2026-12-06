package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultBaseURL         = "https://api.github.com"
	defaultTimeout         = 20 * time.Second
	defaultMaxResponseSize = 2 << 20
	defaultMaxOutputChars  = 20_000
	apiVersion             = "2022-11-28"
	userAgent              = "personal-ai-assistant/1.0"
)

// Config - настройки клиента GitHub.
type Config struct {
	Token            string
	BaseURL          string
	Timeout          time.Duration
	MaxResponseBytes int64
	MaxOutputChars   int
}

func (c Config) withDefaults() Config {
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if c.BaseURL == "" {
		c.BaseURL = defaultBaseURL
	}
	if c.Timeout <= 0 {
		c.Timeout = defaultTimeout
	}
	if c.MaxResponseBytes <= 0 {
		c.MaxResponseBytes = defaultMaxResponseSize
	}
	if c.MaxOutputChars <= 0 {
		c.MaxOutputChars = defaultMaxOutputChars
	}
	return c
}

type client struct {
	cfg  Config
	http *http.Client
}

func newClient(cfg Config) *client {
	cfg = cfg.withDefaults()
	return &client{
		cfg:  cfg,
		http: &http.Client{Timeout: cfg.Timeout},
	}
}

// do выполняет запрос к GitHub API и возвращает статус, служебные заголовки и тело.
// path должен быть путём API, начинающимся с «/»; полный URL не принимается,
// чтобы токен нельзя было отправить на чужой хост.
func (c *client) do(ctx context.Context, method, path string, query map[string]string, body json.RawMessage, accept string) (string, error) {
	endpoint, err := c.endpoint(path, query)
	if err != nil {
		return "", err
	}

	var reader io.Reader
	if len(body) > 0 {
		if !json.Valid(body) {
			return "", fmt.Errorf("body must be valid JSON")
		}
		reader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}
	if strings.TrimSpace(accept) == "" {
		accept = "application/vnd.github+json"
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", userAgent)
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("github request: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, c.cfg.MaxResponseBytes+1))
	if err != nil {
		return "", fmt.Errorf("read github response: %w", err)
	}
	truncated := int64(len(data)) > c.cfg.MaxResponseBytes
	if truncated {
		data = data[:c.cfg.MaxResponseBytes]
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := strings.TrimSpace(string(data))
		if detail == "" {
			detail = "(empty response body)"
		}
		return "", fmt.Errorf("%s %s: status %d: %s", method, path, resp.StatusCode, truncate(detail, c.cfg.MaxOutputChars))
	}

	return c.formatResponse(resp, data, truncated), nil
}

// endpoint собирает URL из базового адреса и относительного пути,
// добавляя query-параметры. Полные URL и смена хоста запрещены.
func (c *client) endpoint(path string, query map[string]string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("path is required")
	}
	if !strings.HasPrefix(path, "/") {
		return "", fmt.Errorf("path must start with /, for example /repos/owner/repo/issues")
	}

	base, err := url.Parse(c.cfg.BaseURL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return "", fmt.Errorf("invalid github api base url %q", c.cfg.BaseURL)
	}
	target, err := url.Parse(c.cfg.BaseURL + path)
	if err != nil {
		return "", fmt.Errorf("invalid path %q: %w", path, err)
	}
	if !strings.EqualFold(target.Scheme, base.Scheme) || !strings.EqualFold(target.Host, base.Host) {
		return "", fmt.Errorf("path must stay on the configured github host %q", base.Host)
	}

	if len(query) > 0 {
		values := target.Query()
		for key, value := range query {
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			values.Set(key, value)
		}
		target.RawQuery = values.Encode()
	}
	return target.String(), nil
}

// formatResponse готовит ответ GitHub для модели: статус, лимиты, следующая
// страница пагинации и тело (JSON форматируется с отступами).
func (c *client) formatResponse(resp *http.Response, body []byte, truncated bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "HTTP %d %s\n", resp.StatusCode, http.StatusText(resp.StatusCode))
	if remaining := resp.Header.Get("X-RateLimit-Remaining"); remaining != "" {
		fmt.Fprintf(&out, "Rate limit remaining: %s", remaining)
		if reset := resp.Header.Get("X-RateLimit-Reset"); reset != "" {
			fmt.Fprintf(&out, ", reset (unix): %s", reset)
		}
		out.WriteString("\n")
	}
	if next := nextPage(resp.Header.Get("Link")); next != "" {
		fmt.Fprintf(&out, "Next page: %s\n", next)
	}
	out.WriteString("\n")

	text := strings.TrimSpace(string(body))
	if json.Valid(body) {
		var buf bytes.Buffer
		if err := json.Indent(&buf, body, "", "  "); err == nil {
			text = buf.String()
		}
	}
	if text == "" {
		text = "(empty response body)"
	}
	out.WriteString(truncate(text, c.cfg.MaxOutputChars))
	if truncated {
		out.WriteString("\n… (response truncated by size limit)")
	}
	return strings.TrimRight(out.String(), "\n")
}

// nextPage извлекает URL следующей страницы из заголовка Link.
func nextPage(link string) string {
	for _, part := range strings.Split(link, ",") {
		fields := strings.Split(part, ";")
		if len(fields) < 2 {
			continue
		}
		if !strings.Contains(fields[1], `rel="next"`) {
			continue
		}
		url := strings.TrimSpace(fields[0])
		return strings.Trim(url, "<>")
	}
	return ""
}

func truncate(value string, max int) string {
	runes := []rune(value)
	if max <= 0 || len(runes) <= max {
		return value
	}
	return string(runes[:max]) + "\n… (truncated)"
}
