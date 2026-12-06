package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"personal-ai-assistant/internal/gateway"
	"personal-ai-assistant/internal/tools/sandbox"
)

const (
	defaultShellTimeout = 15 * time.Second
	maxOutputBytes      = 24 * 1024
)

type ShellOptions struct {
	WorkspaceRoot   string
	SandboxImage    string // например "assistant-sandbox:latest"; если пусто — локальная оболочка
	DefaultTimeout  time.Duration
	RequireApproval bool
}

type ShellTool struct {
	opts ShellOptions
}

func NewShellTool(opts ShellOptions) *ShellTool {
	if opts.DefaultTimeout <= 0 {
		opts.DefaultTimeout = defaultShellTimeout
	}
	if opts.WorkspaceRoot == "" {
		opts.WorkspaceRoot = "."
	}
	return &ShellTool{opts: opts}
}

func (t *ShellTool) Name() string {
	return "run_command"
}

func (t *ShellTool) Definition() gateway.ToolDefinition {
	return gateway.ToolDefinition{
		Type: "function",
		Function: gateway.FunctionDefinition{
			Name:        "run_command",
			Description: "Execute a shell command in the workspace directory (inside an isolated Docker container when configured) with timeout and output limit.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{
						"type":        "string",
						"description": "Shell command to run",
					},
					"workdir": map[string]any{
						"type":        "string",
						"description": "Relative directory inside workspace root (default is root)",
					},
					"timeout_sec": map[string]any{
						"type":        "integer",
						"description": "Timeout in seconds (default 15, max 120)",
					},
				},
				"required": []string{"command"},
			},
		},
	}
}

type shellArgs struct {
	Command    string `json:"command"`
	Workdir    string `json:"workdir"`
	TimeoutSec int    `json:"timeout_sec"`
}

func (t *ShellTool) Execute(ctx context.Context, rawArgs json.RawMessage) (string, error) {
	var args shellArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return "", fmt.Errorf("parse shell args: %w", err)
	}
	if strings.TrimSpace(args.Command) == "" {
		return "", fmt.Errorf("command must not be empty")
	}

	absWorkdir, _, err := sandbox.Resolve(t.opts.WorkspaceRoot, args.Workdir)
	if err != nil {
		return "", fmt.Errorf("invalid workdir: %w", err)
	}

	timeout := t.opts.DefaultTimeout
	if args.TimeoutSec > 0 {
		if args.TimeoutSec > 120 {
			args.TimeoutSec = 120
		}
		timeout = time.Duration(args.TimeoutSec) * time.Second
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := t.buildCmd(runCtx, absWorkdir, args.Command)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err = cmd.Run()
	outStr := truncateOutput(stdout.String(), maxOutputBytes)
	errStr := truncateOutput(stderr.String(), maxOutputBytes)

	var sb strings.Builder
	if outStr != "" {
		sb.WriteString("STDOUT:\n")
		sb.WriteString(outStr)
		sb.WriteString("\n")
	}
	if errStr != "" {
		sb.WriteString("STDERR:\n")
		sb.WriteString(errStr)
		sb.WriteString("\n")
	}
	if runCtx.Err() == context.DeadlineExceeded {
		sb.WriteString(fmt.Sprintf("STATUS: timed out after %s\n", timeout))
		return sb.String(), nil
	}
	if err != nil {
		sb.WriteString(fmt.Sprintf("STATUS: exit error (%v)\n", err))
		return sb.String(), nil
	}
	sb.WriteString("STATUS: ok\n")
	return sb.String(), nil
}

func (t *ShellTool) buildCmd(ctx context.Context, absWorkdir, command string) *exec.Cmd {
	if strings.TrimSpace(t.opts.SandboxImage) != "" {
		mount := filepath.ToSlash(absWorkdir) + ":/workspace"
		dockerArgs := []string{
			"run", "--rm",
			"--network", "none",
			"--memory", "1g",
			"--cpus", "2",
			"--pids-limit", "128",
			"-v", mount,
			"-w", "/workspace",
		}
		// Кэш Go-модулей с хоста, чтобы `go build` внутри песочницы не скачивал всё заново.
		if goPath := os.Getenv("GOPATH"); goPath != "" {
			modCache := filepath.ToSlash(filepath.Join(goPath, "pkg", "mod"))
			dockerArgs = append(dockerArgs, "-v", modCache+":/go/pkg/mod")
		}
		dockerArgs = append(dockerArgs, t.opts.SandboxImage, "sh", "-c", command)
		return exec.CommandContext(ctx, "docker", dockerArgs...)
	}

	if runtime.GOOS == "windows" {
		if pwsh, err := exec.LookPath("pwsh"); err == nil {
			cmd := exec.CommandContext(ctx, pwsh, "-NoProfile", "-NonInteractive", "-Command", command)
			cmd.Dir = absWorkdir
			return cmd
		}
		cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", command)
		cmd.Dir = absWorkdir
		return cmd
	}

	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = absWorkdir
	return cmd
}

func truncateOutput(s string, limit int) string {
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	// Режем по границе руны, иначе многобайтовый UTF-8 (кириллица) ломается посередине.
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n... [truncated]"
}

func (t *ShellTool) RequiresApproval() bool {
	return t.opts.RequireApproval
}
