package tools

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"personal-ai-assistant/internal/tools/sandbox"
)

// InstructionFileNames — имена файлов, которые агент считывает как инструкции проекта.
// Порядок важен: файлы перечислены от общего к частному.
var InstructionFileNames = []string{"AGENTS.md", "SKILL.md"}

// Instruction — текст одного файла инструкций и его расположение в workspace.
type Instruction struct {
	Path    string // относительный путь от корня workspace
	Content string
}

// LoadInstructions читает AGENTS.md и SKILL.md из корня workspace.
func (r *Registry) LoadInstructions() (string, error) {
	sections, err := r.collectInstructions(".")
	if err != nil {
		return "", err
	}
	return strings.Join(sections, "\n\n"), nil
}

// LoadInstructionsFor читает файлы инструкций, применимые к файлу или каталогу userPath:
// сначала файлы из корня workspace, затем из каждого каталога на пути к цели
// (более глубокие файлы дополняют, а не заменяют корневые). Путь может ещё не существовать —
// тогда берётся ближайший существующий каталог.
func (r *Registry) LoadInstructionsFor(userPath string) (string, error) {
	userPath = strings.TrimSpace(userPath)
	if userPath == "" {
		userPath = "."
	}
	_, rel, err := sandbox.Resolve(r.root, userPath)
	if err != nil {
		// Несуществующий путь: проверяем через Resolve ближайший существующий предок,
		// чтобы traversal и symlink-проверки работали и для новых файлов.
		rel, err = r.resolveMissingRel(userPath)
		if err != nil {
			return "", err
		}
	}
	if sandbox.IsBlocked(rel) {
		return "", fmt.Errorf("access to %q is not allowed", rel)
	}

	dir := rel
	if !r.isDir(rel) {
		dir = filepath.Dir(rel)
	}

	var sections []string
	for _, dirRel := range instructionChain(dir) {
		found, err := r.collectInstructions(dirRel)
		if err != nil {
			return "", err
		}
		sections = append(sections, found...)
	}
	return strings.Join(sections, "\n\n"), nil
}

// isDir сообщает, является ли rel существующим каталогом. Для несуществующих путей
// считается файлом (например, "docs/new.md"), если basename не выглядит как каталог.
func (r *Registry) isDir(rel string) bool {
	info, err := os.Stat(filepath.Join(r.root, filepath.FromSlash(rel)))
	return err == nil && info.IsDir()
}

// resolveMissingRel возвращает относительный путь для userPath, который ещё не существует,
// проверив через sandbox.ResolveAllowMissing ближайший существующий каталог.
func (r *Registry) resolveMissingRel(userPath string) (string, error) {
	_, rel, err := sandbox.ResolveAllowMissing(r.root, userPath)
	return rel, err
}

// instructionChain возвращает цепочку каталогов от корня workspace до rel включительно:
// "a/b/c" -> [".", "a", "a/b", "a/b/c"].
func instructionChain(rel string) []string {
	rel = filepath.ToSlash(rel)
	if rel == "" || rel == "." {
		return []string{"."}
	}
	parts := strings.Split(rel, "/")
	chain := make([]string, 0, len(parts)+1)
	chain = append(chain, ".")
	for i := range parts {
		chain = append(chain, strings.Join(parts[:i+1], "/"))
	}
	return chain
}

// collectInstructions читает AGENTS.md и SKILL.md из одного каталога.
func (r *Registry) collectInstructions(dirRel string) ([]string, error) {
	var sections []string
	for _, name := range InstructionFileNames {
		fileRel := name
		if dirRel != "." {
			fileRel = dirRel + "/" + name
		}
		content, err := r.readInstructionFile(fileRel)
		if err != nil {
			return nil, err
		}
		if content == "" {
			continue
		}
		header := "# " + fileRel
		// Если файл уже начинается с заголовка H1, не дублируем его.
		if strings.HasPrefix(content, "# ") {
			header = "<!-- " + fileRel + " -->"
		}
		sections = append(sections, header+"\n"+content)
	}
	return sections, nil
}

func (r *Registry) readInstructionFile(rel string) (string, error) {
	abs, resolvedRel, err := sandbox.Resolve(r.root, rel)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("resolve %s: %w", rel, err)
	}
	if sandbox.IsBlocked(resolvedRel) {
		return "", fmt.Errorf("access to %q is not allowed", resolvedRel)
	}

	info, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("stat %s: %w", rel, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%s is a directory", rel)
	}
	if info.Size() > sandbox.MaxFileSize {
		return "", fmt.Errorf("%s is too large (%d bytes, limit %d)", rel, info.Size(), sandbox.MaxFileSize)
	}

	content, err := os.ReadFile(abs)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", rel, err)
	}
	if bytes.IndexByte(content, 0) >= 0 {
		return "", fmt.Errorf("%s appears to be binary", rel)
	}

	return strings.TrimSpace(string(content)), nil
}
