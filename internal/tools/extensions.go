package tools

import (
	"context"
	"log/slog"
	"time"

	"personal-ai-assistant/internal/config"
	"personal-ai-assistant/internal/mcp"
)

// RegisterExtensions добавляет shell-инструмент и опциональные MCP-инструменты в реестр.
// Возвращает функцию cleanup, которую нужно вызвать через defer при завершении работы.
func RegisterExtensions(ctx context.Context, reg *Registry, cfg *config.Config, logger *slog.Logger) func() {
	if logger == nil {
		logger = slog.Default()
	}

	reg.Register(NewShellTool(ShellOptions{
		WorkspaceRoot:   reg.Root(),
		SandboxImage:    cfg.ShellSandboxImage,
		DefaultTimeout:  time.Duration(cfg.ShellTimeoutSec) * time.Second,
		RequireApproval: true,
	}))

	if cfg.MCPServerCommand == "" {
		return func() {}
	}

	mcpClient, err := mcp.Start(ctx, mcp.ServerConfig{
		Name:    cfg.MCPServerName,
		Command: cfg.MCPServerCommand,
		Args:    cfg.MCPServerArgs,
	})
	if err != nil {
		logger.Warn("failed to start mcp server", "server", cfg.MCPServerName, "err", err)
		return func() {}
	}

	mcpTools, err := mcpClient.ListTools()
	if err != nil {
		logger.Warn("failed to list mcp tools", "server", cfg.MCPServerName, "err", err)
		_ = mcpClient.Close()
		return func() {}
	}

	for _, adapter := range mcp.WrapTools(mcpClient, mcpTools) {
		reg.Register(adapter)
	}
	logger.Info("registered mcp tools", "server", cfg.MCPServerName, "count", len(mcpTools))

	return func() {
		_ = mcpClient.Close()
	}
}
