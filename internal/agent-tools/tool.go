package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"personal-ai-assistant/internal/gateway"
)

// Tool описывает инструмент, который модель может вызвать во время Agent Loop.
type Tool interface {
	Name() string
	Definition() gateway.ToolDefinition
	Execute(ctx context.Context, argsJSON string) (string, error)
}

// Registry хранит зарегистрированные инструменты и отдаёт их схемы для LLM.
type Registry struct {
	byName map[string]Tool
	order  []Tool
}

func NewRegistry(tools ...Tool) *Registry {
	r := &Registry{
		byName: make(map[string]Tool, len(tools)),
		order:  make([]Tool, 0, len(tools)),
	}
	for _, t := range tools {
		if t == nil || t.Name() == "" {
			continue
		}
		if _, exists := r.byName[t.Name()]; exists {
			continue
		}
		r.byName[t.Name()] = t
		r.order = append(r.order, t)
	}
	return r
}

func (r *Registry) Get(name string) (Tool, bool) {
	if r == nil {
		return nil, false
	}
	t, ok := r.byName[name]
	return t, ok
}

func (r *Registry) Definitions() []gateway.ToolDefinition {
	if r == nil || len(r.order) == 0 {
		return nil
	}
	defs := make([]gateway.ToolDefinition, 0, len(r.order))
	for _, t := range r.order {
		defs = append(defs, t.Definition())
	}
	return defs
}

func executeToolCall(ctx context.Context, r *Registry, name, argsJSON string) (result string) {
	tool, ok := r.Get(name)
	if !ok {
		return fmt.Sprintf(`{"error":"unknown tool: %s"}`, name)
	}
	if strings.TrimSpace(argsJSON) != "" && !json.Valid([]byte(argsJSON)) {
		return `{"error":"invalid JSON arguments"}`
	}

	defer func() {
		if rec := recover(); rec != nil {
			result = fmt.Sprintf(`{"error":"tool panic: %v"}`, rec)
		}
	}()

	out, err := tool.Execute(ctx, argsJSON)
	if err != nil {
		return fmt.Sprintf(`{"error":%q}`, err.Error())
	}
	return out
}
