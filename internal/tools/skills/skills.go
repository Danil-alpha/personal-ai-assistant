package skills

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"personal-ai-assistant/internal/tools/sandbox"
)

const (
	DirName  = "skills"
	FileName = "SKILL.md"

	maxNameLen        = 64
	maxDescriptionLen = 1024
	maxCompatLen      = 500
)

// namePattern — имя скилла: строчные латинские буквы, цифры и одиночные дефисы,
// без дефиса в начале и конце (см. спецификацию).
var namePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Skill — один скилл: метаданные из YAML-шапки и Markdown-тело.
type Skill struct {
	Name          string
	Description   string
	License       string
	Compatibility string
	Metadata      map[string]string
	AllowedTools  string
	// Dir — относительный путь каталога скилла, например "skills/pdf-processing".
	Dir string
	// Body — инструкции после шапки.
	Body string
}

// Catalog — скиллы, найденные в workspace.
type Catalog struct {
	skills []Skill
	byName map[string]Skill
}

// Load находит скиллы в root/skills/<name>/SKILL.md. Если каталога skills нет,
// возвращается пустой каталог. Скилл с неверным SKILL.md считается ошибкой.
func Load(root string) (*Catalog, error) {
	catalog := &Catalog{byName: make(map[string]Skill)}

	entries, err := os.ReadDir(filepath.Join(root, DirName))
	if err != nil {
		if os.IsNotExist(err) {
			return catalog, nil
		}
		return nil, fmt.Errorf("read %s: %w", DirName, err)
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		skill, err := loadSkill(root, entry.Name())
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		catalog.skills = append(catalog.skills, skill)
	}

	sort.Slice(catalog.skills, func(i, j int) bool {
		return catalog.skills[i].Name < catalog.skills[j].Name
	})
	for _, skill := range catalog.skills {
		catalog.byName[skill.Name] = skill
	}
	return catalog, nil
}

// List возвращает скиллы, отсортированные по имени.
func (c *Catalog) List() []Skill {
	out := make([]Skill, len(c.skills))
	copy(out, c.skills)
	return out
}

// Names возвращает имена скиллов в том же порядке, что и List.
func (c *Catalog) Names() []string {
	names := make([]string, 0, len(c.skills))
	for _, skill := range c.skills {
		names = append(names, skill.Name)
	}
	return names
}

// Get возвращает скилл по имени.
func (c *Catalog) Get(name string) (Skill, bool) {
	skill, ok := c.byName[strings.TrimSpace(name)]
	return skill, ok
}

// Prompt возвращает список скиллов вида "name — description" для системного промпта.
// Возвращается только метаданные: полное тело модель загружает через load_skill.
func (c *Catalog) Prompt() string {
	if len(c.skills) == 0 {
		return ""
	}
	var out strings.Builder
	for _, skill := range c.skills {
		fmt.Fprintf(&out, "- %s — %s\n", skill.Name, skill.Description)
	}
	return strings.TrimRight(out.String(), "\n")
}

// loadSkill читает и проверяет один каталог скилла.
func loadSkill(root, dirName string) (Skill, error) {
	rel := filepath.Join(DirName, dirName, FileName)

	abs, resolvedRel, err := sandbox.Resolve(root, rel)
	if err != nil {
		return Skill{}, err
	}
	if sandbox.IsBlocked(resolvedRel) {
		return Skill{}, fmt.Errorf("access to %q is not allowed", resolvedRel)
	}

	info, err := os.Stat(abs)
	if err != nil {
		return Skill{}, err
	}
	if info.IsDir() {
		return Skill{}, fmt.Errorf("%s is a directory", filepath.ToSlash(rel))
	}
	if info.Size() > sandbox.MaxFileSize {
		return Skill{}, fmt.Errorf("%s is too large (%d bytes, limit %d)", filepath.ToSlash(rel), info.Size(), sandbox.MaxFileSize)
	}

	data, err := os.ReadFile(abs)
	if err != nil {
		return Skill{}, err
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return Skill{}, fmt.Errorf("%s appears to be binary", filepath.ToSlash(rel))
	}

	skill, err := Parse(string(data))
	if err != nil {
		return Skill{}, fmt.Errorf("%s: %w", filepath.ToSlash(rel), err)
	}
	if skill.Name != dirName {
		return Skill{}, fmt.Errorf("%s: name %q must match the directory name %q", filepath.ToSlash(rel), skill.Name, dirName)
	}
	skill.Dir = filepath.ToSlash(filepath.Join(DirName, dirName))
	return skill, nil
}

type frontmatter struct {
	Name          string         `yaml:"name"`
	Description   string         `yaml:"description"`
	License       string         `yaml:"license"`
	Compatibility string         `yaml:"compatibility"`
	Metadata      map[string]any `yaml:"metadata"`
	AllowedTools  string         `yaml:"allowed-tools"`
}

// Parse разбирает содержимое SKILL.md: YAML-шапку между линиями --- и Markdown-тело.
// Проверяет обязательные поля и ограничения спецификации, кроме соответствия имени
// каталогу — его проверяет Load, потому что знает имя каталога.
func Parse(content string) (Skill, error) {
	head, body, err := splitFrontmatter(content)
	if err != nil {
		return Skill{}, err
	}

	var meta frontmatter
	if err := yaml.Unmarshal([]byte(head), &meta); err != nil {
		return Skill{}, fmt.Errorf("invalid YAML frontmatter: %w", err)
	}

	skill := Skill{
		Name:          strings.TrimSpace(meta.Name),
		Description:   strings.TrimSpace(meta.Description),
		License:       strings.TrimSpace(meta.License),
		Compatibility: strings.TrimSpace(meta.Compatibility),
		AllowedTools:  strings.TrimSpace(meta.AllowedTools),
		Body:          strings.TrimSpace(body),
	}
	if len(meta.Metadata) > 0 {
		skill.Metadata = make(map[string]string, len(meta.Metadata))
		for key, value := range meta.Metadata {
			skill.Metadata[key] = fmt.Sprint(value)
		}
	}

	switch {
	case skill.Name == "":
		return Skill{}, errors.New("name is required")
	case len(skill.Name) > maxNameLen || !namePattern.MatchString(skill.Name):
		return Skill{}, fmt.Errorf("name %q must be 1-%d characters: lowercase letters, digits and single hyphens, not starting or ending with a hyphen", skill.Name, maxNameLen)
	}
	switch {
	case skill.Description == "":
		return Skill{}, errors.New("description is required")
	case utf8.RuneCountInString(skill.Description) > maxDescriptionLen:
		return Skill{}, fmt.Errorf("description exceeds %d characters", maxDescriptionLen)
	}
	if utf8.RuneCountInString(skill.Compatibility) > maxCompatLen {
		return Skill{}, fmt.Errorf("compatibility exceeds %d characters", maxCompatLen)
	}
	return skill, nil
}

// splitFrontmatter отделяет YAML-шапку от тела. Шапка должна начинаться с первой строки
// файла и заканчиваться линией ---.
func splitFrontmatter(content string) (head, body string, err error) {
	content = strings.TrimPrefix(content, "\ufeff")
	lines := strings.Split(content, "\n")

	if len(lines) == 0 || strings.TrimRight(lines[0], "\r") != "---" {
		return "", "", errors.New("SKILL.md must start with YAML frontmatter delimited by ---")
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimRight(lines[i], "\r") == "---" {
			return strings.Join(lines[1:i], "\n"), strings.Join(lines[i+1:], "\n"), nil
		}
	}
	return "", "", errors.New("SKILL.md frontmatter is not terminated by ---")
}
