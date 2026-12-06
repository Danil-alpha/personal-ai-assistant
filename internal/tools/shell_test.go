package tools

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
)

func TestShellToolDecodesConsoleOutput(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("локальная оболочка на Windows - PowerShell, пишущий кириллицу в кодировке консоли")
	}
	tool := NewShellTool(ShellOptions{WorkspaceRoot: t.TempDir()})

	out, err := tool.Execute(context.Background(), json.RawMessage(`{"command":"Write-Output 'строка'"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if want := "STDOUT:\nстрока\nSTATUS: ok\n"; out != want {
		t.Fatalf("Execute = %q, want %q", out, want)
	}
}

func TestShellToolDefinitionNamesShell(t *testing.T) {
	sandboxed := NewShellTool(ShellOptions{WorkspaceRoot: ".", SandboxImage: "assistant-sandbox:latest"})
	if got := sandboxed.Definition().Function.Description; !strings.Contains(got, "Docker") {
		t.Fatalf("sandboxed description = %q, want it to name the Docker container", got)
	}

	// Без песочницы описание должно называть оболочку хоста: иначе модель предполагает bash.
	local := NewShellTool(ShellOptions{WorkspaceRoot: "."}).Definition().Function.Description
	if strings.Contains(local, "Docker") {
		t.Fatalf("local description = %q, want no Docker", local)
	}
	if runtime.GOOS == "windows" && !strings.Contains(local, "PowerShell") {
		t.Fatalf("local description = %q, want it to name PowerShell", local)
	}
}
