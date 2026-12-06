package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/tools/filetools"
	"personal-ai-assistant/internal/tools/skills"
)

type Tool interface {
	Name() string
	Definition() gateway.ToolDefinition
	Execute(ctx context.Context, args json.RawMessage) (string, error)
}

// ApprovalRequired реализуют инструменты, которые меняют состояние (файлы, внешние системы).
// Agent Loop запрашивает подтверждение пользователя перед их выполнением.
type ApprovalRequired interface {
	RequiresApproval() bool
}

type Registry struct {
	root         string
	tools        map[string]Tool
	skillCatalog *skills.Catalog
}

func NewRegistry(root string) (*Registry, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace root: %w", err)
	}

	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace root symlinks: %w", err)
	}

	info, err := os.Stat(resolved)
	if err != nil {
		return nil, fmt.Errorf("stat workspace root: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("workspace root %q is not a directory", root)
	}

	registry := &Registry{
		root:  resolved,
		tools: make(map[string]Tool),
	}

	catalog, err := skills.Load(resolved)
	if err != nil {
		return nil, fmt.Errorf("load skills: %w", err)
	}
	registry.skillCatalog = catalog

	registry.Register(filetools.NewReadFile(resolved))
	registry.Register(filetools.NewWriteFile(resolved))
	registry.Register(filetools.NewEditFile(resolved))
	registry.Register(filetools.NewListDir(resolved))
	registry.Register(filetools.NewTree(resolved))
	registry.Register(filetools.NewSearchFiles(resolved))
	registry.Register(NewInstructionsTool(registry))
	registry.Register(NewLoadSkillTool(catalog))
	registry.Register(CurrentTimeTool{})
	return registry, nil
}

func (r *Registry) Root() string {
	return r.root
}

// SkillsPrompt возвращает список доступных скиллов "name — description" для системного промпта.
// Полные инструкции модели нужно запрашивать через инструмент load_skill.
func (r *Registry) SkillsPrompt() string {
	return r.skillCatalog.Prompt()
}

func (r *Registry) Register(t Tool) {
	r.tools[t.Name()] = t
}

func (r *Registry) Definitions() []gateway.ToolDefinition {
	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	sort.Strings(names)

	defs := make([]gateway.ToolDefinition, 0, len(names))
	for _, name := range names {
		defs = append(defs, r.tools[name].Definition())
	}
	return defs
}

func (r *Registry) Execute(ctx context.Context, name string, args json.RawMessage) (string, error) {
	tool, ok := r.tools[name]
	if !ok {
		return "", fmt.Errorf("unknown tool %q", name)
	}
	return tool.Execute(ctx, args)
}

func (r *Registry) ExecuteCall(ctx context.Context, call gateway.ToolCall) (string, error) {
	return r.Execute(ctx, call.Function.Name, json.RawMessage(call.Function.Arguments))
}

// RequiresApproval сообщает, нужно ли подтверждение пользователя перед выполнением инструмента.
func (r *Registry) RequiresApproval(name string) bool {
	tool, ok := r.tools[name]
	if !ok {
		return false
	}
	required, ok := tool.(ApprovalRequired)
	return ok && required.RequiresApproval()
}

func (r *Registry) RegisterShell(opts ShellOptions) {
	if opts.WorkspaceRoot == "" {
		opts.WorkspaceRoot = r.root
	}
	r.Register(NewShellTool(opts))
}
