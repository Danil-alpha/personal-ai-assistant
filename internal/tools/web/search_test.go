package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newSearchServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *Search) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server, NewSearch(Config{SearchURL: server.URL, Timeout: 2 * time.Second, MaxResults: 5, SnippetRunes: 300})
}

func searchJSON(results string, unresponsive string) string {
	return `{"results":[` + results + `],"unresponsive_engines":[` + unresponsive + `]}`
}

func TestSearch_ReturnsFormattedResults(t *testing.T) {
	_, tool := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			t.Errorf("path = %q, want /search", r.URL.Path)
		}
		if got := r.URL.Query().Get("format"); got != "json" {
			t.Errorf("format = %q, want json", got)
		}
		if got := r.URL.Query().Get("q"); got != "go 1.27 release notes" {
			t.Errorf("q = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(searchJSON(`{"title":"Go 1.27 Release Notes","url":"https://go.dev/doc/go1.27","content":"The latest Go release.","engine":"duckduckgo"},{"title":"Duplicate","url":"https://go.dev/doc/go1.27","content":"same url"},{"title":"No URL","url":"","content":"x"}`, ``)))
	})

	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"go 1.27 release notes"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	for _, want := range []string{`Search results for "go 1.27 release notes":`, "1. Go 1.27 Release Notes", "   https://go.dev/doc/go1.27", "   The latest Go release."} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "2. ") || strings.Contains(out, "Duplicate") || strings.Contains(out, "No URL") {
		t.Errorf("duplicates and results without url must be skipped:\n%s", out)
	}
}

func TestSearch_RespectsMaxResults(t *testing.T) {
	var results strings.Builder
	for i := 0; i < 8; i++ {
		fmt.Fprintf(&results, `{"title":"T","url":"https://example.com/%d","content":"c"},`, i)
	}
	_, tool := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(searchJSON(strings.TrimRight(results.String(), ","), ``)))
	})

	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"x","max_results":2}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "1. T\n   https://example.com/0") || !strings.Contains(out, "2. T\n   https://example.com/1") || strings.Contains(out, "3. ") {
		t.Fatalf("expected exactly 2 results:\n%s", out)
	}
}

func TestSearch_NoResults(t *testing.T) {
	_, tool := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(searchJSON(``, `["google","timeout"],["bing","CAPTCHA"]`)))
	})
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"x"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "No results found") || !strings.Contains(out, "google (timeout)") || !strings.Contains(out, "bing (CAPTCHA)") {
		t.Fatalf("output = %q", out)
	}
}

func TestSearch_TruncatesSnippet(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(searchJSON(`{"title":"T","url":"https://example.com/","content":"`+strings.Repeat("y", 400)+`"}`, ``)))
	}))
	defer server.Close()
	tool := NewSearch(Config{SearchURL: server.URL, SnippetRunes: 50})

	out, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"x"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, strings.Repeat("y", 50)+"…") || strings.Contains(out, strings.Repeat("y", 51)) {
		t.Fatalf("snippet must be truncated to 50 runes:\n%s", out)
	}
}

func TestSearch_ForbiddenMentionsJsonFormat(t *testing.T) {
	_, tool := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	_, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"x"}`))
	if err == nil || !strings.Contains(err.Error(), "json format") {
		t.Fatalf("expected hint about json format, got %v", err)
	}
}

func TestSearch_ServerError(t *testing.T) {
	_, tool := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	})
	_, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"x"}`))
	if err == nil || !strings.Contains(err.Error(), "status 500") {
		t.Fatalf("expected status error, got %v", err)
	}
}

func TestSearch_ConnectionRefused(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()

	tool := NewSearch(Config{SearchURL: url})
	_, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"x"}`))
	if err == nil || !strings.Contains(err.Error(), "SearXNG") {
		t.Fatalf("expected SearXNG connection error, got %v", err)
	}
}

func TestSearch_Timeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer server.Close()
	defer close(release)

	tool := NewSearch(Config{SearchURL: server.URL, Timeout: 50 * time.Millisecond})
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"x"}`)); err == nil {
		t.Fatal("expected timeout error, got nil")
	}
}

func TestSearch_InvalidArguments(t *testing.T) {
	tool := NewSearch(Config{})
	for _, raw := range []string{`{}`, `{"query":"  "}`, `not-json`} {
		if _, err := tool.Execute(context.Background(), json.RawMessage(raw)); err == nil {
			t.Errorf("Execute(%s): expected error, got nil", raw)
		}
	}
}

func TestSearch_CanceledContext(t *testing.T) {
	tool := NewSearch(Config{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := tool.Execute(ctx, json.RawMessage(`{"query":"x"}`)); err == nil {
		t.Fatal("canceled context: expected error, got nil")
	}
}

func TestSearch_Definition(t *testing.T) {
	def := NewSearch(Config{}).Definition()
	if def.Function.Name != "web_search" || def.Type != "function" {
		t.Fatalf("unexpected definition: %+v", def.Function)
	}
	if _, ok := def.Function.Parameters["properties"]; !ok {
		t.Fatal("parameters are missing properties")
	}
}

func TestConfig_Defaults(t *testing.T) {
	cfg := Config{}.withDefaults()
	if cfg.SearchURL != "http://localhost:8888" || cfg.Timeout != 12*time.Second || cfg.MaxResults != 5 ||
		cfg.SnippetRunes != 300 || cfg.FetchMaxBytes != 1024*1024 || cfg.FetchMaxChars != 12_000 {
		t.Fatalf("defaults = %+v", cfg)
	}
	custom := Config{SearchURL: "http://example.org/"}.withDefaults()
	if custom.SearchURL != "http://example.org/" {
		t.Fatalf("SearchURL must be kept, got %q", custom.SearchURL)
	}
}
