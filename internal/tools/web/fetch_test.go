package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newFetchTool(serverURL string, mutate func(*Config)) *Fetch {
	cfg := Config{Timeout: 2 * time.Second, AllowPrivateNetworks: true}
	if mutate != nil {
		mutate(&cfg)
	}
	return NewFetch(cfg)
}

// servePage поднимает локальный сервер и возвращает инструмент fetch_url и адрес сервера.
func servePage(t *testing.T, handler http.HandlerFunc) (*Fetch, string) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return newFetchTool(server.URL, nil), server.URL
}

func pageArgs(t *testing.T, pageURL string, extra string) json.RawMessage {
	t.Helper()
	args, err := json.Marshal(map[string]any{"url": pageURL})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	if extra != "" {
		args = json.RawMessage(strings.TrimSuffix(string(args), "}") + "," + extra + "}")
	}
	return args
}

const samplePage = `<!doctype html>
<html><head><title>Go 1.27 &amp; beyond</title><style>body { color: red; }</style></head>
<body>
<nav>Home Docs Blog</nav>
<script>var secret = "script-content-must-not-appear";</script>
<!-- a comment that must not appear -->
<h1>Heading one</h1>
<p>First&nbsp;paragraph with <b>bold</b> text.</p>
<p>Second paragraph.</p>
</body></html>`

func TestFetch_ExtractsText(t *testing.T) {
	tool, pageURL := servePage(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(samplePage))
	})

	out, err := tool.Execute(context.Background(), pageArgs(t, pageURL, ""))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	for _, want := range []string{"URL: " + pageURL, "Title: Go 1.27 & beyond", "Heading one", "First paragraph with bold text.", "Second paragraph."} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"script-content", "color: red", "comment that", "<p>", "&nbsp;", "<b>"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("output must not contain %q:\n%s", unwanted, out)
		}
	}
	if strings.Index(out, "Heading one") > strings.Index(out, "Second paragraph") {
		t.Errorf("text order must be preserved:\n%s", out)
	}
}

func TestFetch_PlainText(t *testing.T) {
	tool, pageURL := servePage(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("just text\n"))
	})
	out, err := tool.Execute(context.Background(), pageArgs(t, pageURL, ""))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.HasSuffix(out, "just text") || strings.Contains(out, "Title:") {
		t.Fatalf("output = %q", out)
	}
}

func TestFetch_FollowsRedirectAndReportsFinalURL(t *testing.T) {
	tool, pageURL := servePage(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<p>final page</p>"))
	})

	out, err := tool.Execute(context.Background(), pageArgs(t, pageURL+"/start", ""))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "URL: "+pageURL+"/final") || !strings.Contains(out, "final page") {
		t.Fatalf("output = %q", out)
	}
}

func TestFetch_TooManyRedirects(t *testing.T) {
	tool, pageURL := servePage(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	})
	if _, err := tool.Execute(context.Background(), pageArgs(t, pageURL+"/loop", "")); err == nil {
		t.Fatal("redirect loop: expected error, got nil")
	}
}

func TestFetch_HttpStatusError(t *testing.T) {
	tool, pageURL := servePage(t, func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	_, err := tool.Execute(context.Background(), pageArgs(t, pageURL, ""))
	if err == nil || !strings.Contains(err.Error(), "status 404") {
		t.Fatalf("expected status error, got %v", err)
	}
}

func TestFetch_RejectsUnsupportedContentType(t *testing.T) {
	tool, pageURL := servePage(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("%PDF-1.4"))
	})
	_, err := tool.Execute(context.Background(), pageArgs(t, pageURL, ""))
	if err == nil || !strings.Contains(err.Error(), "unsupported content type") {
		t.Fatalf("expected content type error, got %v", err)
	}
}

func TestFetch_RejectsPageWithoutText(t *testing.T) {
	tool, pageURL := servePage(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><script>only script</script></html>"))
	})
	if _, err := tool.Execute(context.Background(), pageArgs(t, pageURL, "")); err == nil {
		t.Fatal("page without text: expected error, got nil")
	}
}

func TestFetch_TruncatesByMaxChars(t *testing.T) {
	tool, pageURL := servePage(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<p>" + strings.Repeat("word ", 500) + "</p>"))
	})
	out, err := tool.Execute(context.Background(), pageArgs(t, pageURL, `"max_chars":300`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "(truncated)") {
		t.Fatalf("expected truncation marker:\n%s", out)
	}
	if body := out[strings.Index(out, "word"):]; len([]rune(body)) > 300+len("\n… (truncated)") {
		t.Fatalf("body exceeds max_chars: %d runes", len([]rune(body)))
	}
}

func TestFetch_TruncatesByByteLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<p>" + strings.Repeat("a", 2000) + "</p>"))
	}))
	defer server.Close()
	tool := newFetchTool(server.URL, func(cfg *Config) { cfg.FetchMaxBytes = 500 })

	out, err := tool.Execute(context.Background(), pageArgs(t, server.URL, ""))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "page truncated by size limit") {
		t.Fatalf("expected size limit marker:\n%s", out)
	}
}

func TestFetch_RejectsPrivateAndLocalTargets(t *testing.T) {
	tool := NewFetch(Config{Timeout: time.Second})
	for _, raw := range []string{
		"http://localhost/",
		"http://api.localhost/",
		"http://127.0.0.1/",
		"http://127.0.0.1:8080/admin",
		"http://[::1]/",
		"http://10.0.0.1/",
		"http://192.168.1.1/",
		"http://172.16.0.1/",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.64.0.1/",
	} {
		args, _ := json.Marshal(map[string]string{"url": raw})
		_, err := tool.Execute(context.Background(), args)
		if err == nil || !errors.Is(err, errPrivateNetwork) {
			t.Errorf("fetch_url(%q): expected private network error, got %v", raw, err)
		}
	}
}

func TestFetch_RejectsUnsupportedSchemes(t *testing.T) {
	tool := NewFetch(Config{Timeout: time.Second})
	for _, raw := range []string{"ftp://example.com/file", "file:///etc/passwd", "gopher://example.com/"} {
		args, _ := json.Marshal(map[string]string{"url": raw})
		_, err := tool.Execute(context.Background(), args)
		if err == nil || !strings.Contains(err.Error(), "unsupported url scheme") {
			t.Errorf("fetch_url(%q): expected scheme error, got %v", raw, err)
		}
	}
}

func TestFetch_InvalidArguments(t *testing.T) {
	tool := newFetchTool("http://example.com", nil)
	for _, raw := range []string{`{}`, `{"url":"  "}`, `not-json`, `{"url":"://bad"}`} {
		if _, err := tool.Execute(context.Background(), json.RawMessage(raw)); err == nil {
			t.Errorf("Execute(%s): expected error, got nil", raw)
		}
	}
}

func TestFetch_CanceledContext(t *testing.T) {
	tool := newFetchTool("http://example.com", nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := tool.Execute(ctx, json.RawMessage(`{"url":"http://example.com"}`)); err == nil {
		t.Fatal("canceled context: expected error, got nil")
	}
}

func TestCheckURLAllowed_RejectsHostWithoutName(t *testing.T) {
	if err := checkURLAllowed(&url.URL{Scheme: "http"}, false); err == nil {
		t.Fatal("url without host: expected error, got nil")
	}
}

func TestStripHTML(t *testing.T) {
	got := stripHTML("<div><p>A &amp; B</p><p>C</p></div>")
	if got != "A & B\n\nC" {
		t.Fatalf("stripHTML = %q", got)
	}
}

func TestFetch_Definition(t *testing.T) {
	def := NewFetch(Config{}).Definition()
	if def.Function.Name != "fetch_url" || def.Type != "function" {
		t.Fatalf("unexpected definition: %+v", def.Function)
	}
	if _, ok := def.Function.Parameters["properties"]; !ok {
		t.Fatal("parameters are missing properties")
	}
}
