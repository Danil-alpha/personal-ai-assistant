package tools

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"

	"personal-ai-assistant/internal/tools/sandbox"
)

func (r *Registry) LoadInstructions() (string, error) {
	var sections []string
	for _, name := range []string{"AGENTS.md", "SKILL.md"} {
		abs, rel, err := sandbox.Resolve(r.root, name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("resolve %s: %w", name, err)
		}
		if sandbox.IsBlocked(rel) {
			return "", fmt.Errorf("access to %q is not allowed", rel)
		}

		info, err := os.Stat(abs)
		if err != nil {
			return "", fmt.Errorf("stat %s: %w", name, err)
		}
		if info.IsDir() {
			return "", fmt.Errorf("%s is a directory", name)
		}
		if info.Size() > sandbox.MaxFileSize {
			return "", fmt.Errorf("%s is too large (%d bytes, limit %d)", name, info.Size(), sandbox.MaxFileSize)
		}

		content, err := os.ReadFile(abs)
		if err != nil {
			return "", fmt.Errorf("read %s: %w", name, err)
		}
		if bytes.IndexByte(content, 0) >= 0 {
			return "", fmt.Errorf("%s appears to be binary", name)
		}

		sections = append(sections, "# "+name+"\n"+strings.TrimSpace(string(content)))
	}

	return strings.Join(sections, "\n\n"), nil
}
