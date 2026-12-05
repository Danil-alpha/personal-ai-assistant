package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"sync/atomic"
)

type ServerConfig struct {
	Name    string
	Command string
	Args    []string
}

type ToolInfo struct {
	ServerName  string         `json:"-"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type Client struct {
	name   string
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader

	nextID  atomic.Int64
	writeMu sync.Mutex
	readMu  sync.Mutex
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

func Start(ctx context.Context, cfg ServerConfig) (*Client, error) {
	cmd := exec.CommandContext(ctx, cfg.Command, cfg.Args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp stdin pipe: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start mcp server %s: %w", cfg.Name, err)
	}

	c := &Client{
		name:   cfg.Name,
		cmd:    cmd,
		stdin:  stdin,
		stdout: bufio.NewReader(stdoutPipe),
	}

	if err := c.initialize(); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) initialize() error {
	initParams := map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "personal-ai-assistant",
			"version": "0.1.0",
		},
	}
	if _, err := c.call("initialize", initParams); err != nil {
		return fmt.Errorf("mcp initialize (%s): %w", c.name, err)
	}
	// Уведомление об успешной инициализации (без ID)
	return c.notify("notifications/initialized", map[string]any{})
}

func (c *Client) ListTools() ([]ToolInfo, error) {
	raw, err := c.call("tools/list", map[string]any{})
	if err != nil {
		return nil, fmt.Errorf("mcp tools/list (%s): %w", c.name, err)
	}

	var res struct {
		Tools []ToolInfo `json:"tools"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("decode mcp tools/list: %w", err)
	}
	for i := range res.Tools {
		res.Tools[i].ServerName = c.name
	}
	return res.Tools, nil
}

func (c *Client) CallTool(toolName string, args json.RawMessage) (string, error) {
	var parsedArgs any = map[string]any{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &parsedArgs); err != nil {
			return "", fmt.Errorf("unmarshal tool args: %w", err)
		}
	}

	raw, err := c.call("tools/call", map[string]any{
		"name":      toolName,
		"arguments": parsedArgs,
	})
	if err != nil {
		return "", fmt.Errorf("mcp tools/call %s: %w", toolName, err)
	}

	var res struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return string(raw), nil
	}

	var out string
	for _, item := range res.Content {
		if item.Text != "" {
			if out != "" {
				out += "\n"
			}
			out += item.Text
		}
	}
	if out == "" {
		out = string(raw)
	}
	if res.IsError {
		return out, fmt.Errorf("mcp tool %s returned error", toolName)
	}
	return out, nil
}

func (c *Client) notify(method string, params any) error {
	req := rpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.stdin.Write(append(data, '\n'))
	return err
}

func (c *Client) call(method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	req := rpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	}
	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}

	c.readMu.Lock()
	defer c.readMu.Unlock()

	c.writeMu.Lock()
	_, err = c.stdin.Write(append(data, '\n'))
	c.writeMu.Unlock()
	if err != nil {
		return nil, err
	}

	for {
		line, err := c.stdout.ReadBytes('\n')
		if err != nil {
			return nil, err
		}
		var resp rpcResponse
		if err := json.Unmarshal(line, &resp); err != nil {
			continue
		}
		if resp.ID != id {
			continue
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("rpc %d: %s", resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	}
}

func (c *Client) Close() error {
	if c.stdin != nil {
		_ = c.stdin.Close()
	}
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		_ = c.cmd.Wait()
	}
	return nil
}
