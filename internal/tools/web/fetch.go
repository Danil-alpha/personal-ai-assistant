package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"personal-ai-assistant/internal/gateway"
)

// Fetch - инструмент fetch_url: скачивает страницу и возвращает её текст без HTML-тегов.
// Локальные и приватные адреса запрещены (защита от SSRF), размер ответа ограничен.
type Fetch struct {
	cfg    Config
	client *http.Client
}

// NewFetch создаёт инструмент fetch_url.
func NewFetch(cfg Config) *Fetch {
	cfg = cfg.withDefaults()
	return &Fetch{
		cfg: cfg,
		client: &http.Client{
			Timeout:   cfg.Timeout,
			Transport: newGuardedTransport(cfg.AllowPrivateNetworks),
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= maxRedirects {
					return errors.New(maxRedirectsError)
				}
				return checkURLAllowed(req.URL, cfg.AllowPrivateNetworks)
			},
		},
	}
}

func (t *Fetch) Name() string {
	return "fetch_url"
}

func (t *Fetch) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "fetch_url",
			Description: "Download a web page and return its visible text with HTML tags removed, plus the final URL and page title. Use it to read a page found with web_search. Only http and https URLs are allowed; local and private network addresses are blocked. Binary files and non-text content are rejected.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{
						"type":        "string",
						"description": "Absolute http(s) URL of the page to read.",
					},
					"max_chars": map[string]any{
						"type":        "integer",
						"minimum":     200,
						"maximum":     maxFetchChars,
						"description": "Maximum number of characters of page text to return.",
					},
				},
				"required": []string{"url"},
			},
		},
	}
}

type fetchArgs struct {
	URL      string `json:"url"`
	MaxChars int    `json:"max_chars"`
}

func (t *Fetch) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var args fetchArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("parse arguments: %w", err)
		}
	}
	args.URL = strings.TrimSpace(args.URL)
	if args.URL == "" {
		return "", fmt.Errorf("url is required")
	}
	maxChars := args.MaxChars
	if maxChars <= 0 {
		maxChars = t.cfg.FetchMaxChars
	}
	if maxChars > maxFetchChars {
		maxChars = maxFetchChars
	}

	target, err := url.Parse(args.URL)
	if err != nil {
		return "", fmt.Errorf("invalid url: %w", err)
	}
	if err := checkURLAllowed(target, t.cfg.AllowPrivateNetworks); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9,*/*;q=0.5")
	req.Header.Set("User-Agent", newUserAgent())

	resp, err := t.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch %s: %w", target.Redacted(), err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("fetch %s: status %d", target.Redacted(), resp.StatusCode)
	}

	mediaType := ""
	if contentType := resp.Header.Get("Content-Type"); contentType != "" {
		if parsed, _, err := mime.ParseMediaType(contentType); err == nil {
			mediaType = parsed
		}
	}
	isHTML := mediaType == "" || mediaType == "text/html" || mediaType == "application/xhtml+xml"
	if !isHTML && mediaType != "text/plain" {
		return "", fmt.Errorf("fetch %s: unsupported content type %q", target.Redacted(), mediaType)
	}

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, t.cfg.FetchMaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("fetch %s: read body: %w", target.Redacted(), err)
	}
	truncatedBySize := int64(len(rawBody)) > t.cfg.FetchMaxBytes
	content := string(rawBody)

	title := ""
	text := content
	if isHTML {
		title = pageTitle(content)
		text = stripHTML(content)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return "", fmt.Errorf("fetch %s: page contains no readable text", target.Redacted())
	}
	if truncatedBySize {
		text += "\n… (page truncated by size limit)"
	}
	if runes := []rune(text); len(runes) > maxChars {
		text = string(runes[:maxChars]) + "\n… (truncated)"
	}

	var out strings.Builder
	fmt.Fprintf(&out, "URL: %s\n", resp.Request.URL.Redacted())
	if title != "" {
		fmt.Fprintf(&out, "Title: %s\n", title)
	}
	out.WriteString("\n" + text)
	return out.String(), nil
}

var titlePattern = regexp.MustCompile(`(?is)<title\b[^>]*>(.*?)</title>`)

func pageTitle(content string) string {
	match := titlePattern.FindStringSubmatch(content)
	if len(match) < 2 {
		return ""
	}
	return strings.Join(strings.Fields(html.UnescapeString(match[1])), " ")
}

// newGuardedTransport возвращает транспорт, который закрывает соединение, если оно
// установлено с локальным или приватным адресом. Проверка на уровне соединения
// защищает от DNS-rebinding, когда имя разрешается в другой IP после проверки.
func newGuardedTransport(allowPrivate bool) http.RoundTripper {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if allowPrivate {
		return transport
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		if remote, ok := conn.RemoteAddr().(*net.TCPAddr); ok && isForbiddenIP(remote.IP) {
			conn.Close()
			return nil, errPrivateNetwork
		}
		return conn, nil
	}
	// Прокси из окружения может привести к приватному адресу - не используем.
	transport.Proxy = nil
	return transport
}

// checkURLAllowed проверяет схему и, для имени хоста, все IP-адреса, в которые оно
// разрешается. Адрес соединения дополнительно проверяется в newGuardedTransport.
func checkURLAllowed(target *url.URL, allowPrivate bool) error {
	if target.Scheme != "http" && target.Scheme != "https" {
		return fmt.Errorf("unsupported url scheme %q: only http and https are allowed", target.Scheme)
	}
	host := target.Hostname()
	if host == "" {
		return fmt.Errorf("url has no host")
	}
	if allowPrivate {
		return nil
	}
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return errPrivateNetwork
	}
	if ip := net.ParseIP(host); ip != nil {
		if isForbiddenIP(ip) {
			return errPrivateNetwork
		}
		return nil
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(context.Background(), host)
	if err != nil {
		return fmt.Errorf("resolve host %q: %w", host, err)
	}
	for _, addr := range addrs {
		if isForbiddenIP(addr.IP) {
			return errPrivateNetwork
		}
	}
	return nil
}

// carrierGradeNAT - 100.64.0.0/10, не входит в net.IP.IsPrivate.
var carrierGradeNAT = &net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}

func isForbiddenIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() ||
		(ip.To4() != nil && carrierGradeNAT.Contains(ip))
}
