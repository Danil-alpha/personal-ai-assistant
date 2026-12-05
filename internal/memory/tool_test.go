package memory

import (
	"context"
	"encoding/json"
	"testing"

	"personal-ai-assistant/internal/store"
)

func TestSaveTool_Definition(t *testing.T) {
	def := NewSaveTool(nil, "local").Definition()

	if def.Type != "function" {
		t.Fatalf("type = %q, want function", def.Type)
	}
	if def.Function.Name != "save_memory" {
		t.Fatalf("name = %q, want save_memory", def.Function.Name)
	}
	required, ok := def.Function.Parameters["required"].([]string)
	if !ok || len(required) != 1 || required[0] != "content" {
		t.Fatalf("required = %v, want [content]", def.Function.Parameters["required"])
	}
}

func TestSaveTool_Saves(t *testing.T) {
	embedder := &fakeEmbedder{vec: []float64{1, 0, 0}}
	repo := &fakeRepository{}
	tool := NewSaveTool(newTestService(embedder, repo), "local")

	got, err := tool.Execute(context.Background(), json.RawMessage(`{"content":"facts","tags":["pref"]}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if want := `{"id":1,"status":"saved"}`; got != want {
		t.Fatalf("output = %s, want %s", got, want)
	}
	if len(repo.inserts) != 1 || repo.inserts[0].UserID != "local" {
		t.Fatalf("inserts = %+v, want one memory for local", repo.inserts)
	}
}

func TestSaveTool_Duplicate(t *testing.T) {
	existing := store.Memory{ID: 7, UserID: "local", Content: "facts"}
	repo := &fakeRepository{found: []store.Memory{existing}}
	tool := NewSaveTool(newTestService(&fakeEmbedder{}, repo), "local")

	got, err := tool.Execute(context.Background(), json.RawMessage(`{"content":"facts"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if want := `{"id":7,"status":"duplicate"}`; got != want {
		t.Fatalf("output = %s, want %s", got, want)
	}
}

func TestSaveTool_InvalidArguments(t *testing.T) {
	tool := NewSaveTool(newTestService(&fakeEmbedder{}, &fakeRepository{}), "local")

	for _, args := range []string{`not-json`, `{}`, `{"content":"   "}`} {
		if _, err := tool.Execute(context.Background(), json.RawMessage(args)); err == nil {
			t.Errorf("Execute(%s): expected error, got nil", args)
		}
	}
}

func TestSaveTool_DisabledMemory(t *testing.T) {
	tool := NewSaveTool(nil, "local")
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"content":"facts"}`)); err == nil {
		t.Fatal("Execute without service: expected error, got nil")
	}
}
