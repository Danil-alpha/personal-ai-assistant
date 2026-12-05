package filetools

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"personal-ai-assistant/internal/tools/sandbox"
)

var generatedDirectories = map[string]struct{}{
	"node_modules": {},
	"vendor":       {},
	"dist":         {},
	"build":        {},
	"target":       {},
	"coverage":     {},
	".next":        {},
	".nuxt":        {},
	".cache":       {},
	".turbo":       {},
	".gradle":      {},
}

type ignorePattern struct {
	pattern       string
	negated       bool
	directoryOnly bool
	anchored      bool
}

type gitIgnoreMatcher struct {
	root  string
	rules map[string][]ignorePattern
}

func newGitIgnoreMatcher(root string) *gitIgnoreMatcher {
	return &gitIgnoreMatcher{root: root, rules: make(map[string][]ignorePattern)}
}

func isGeneratedPath(rel string) bool {
	for _, segment := range strings.Split(filepath.ToSlash(rel), "/") {
		if _, ok := generatedDirectories[strings.ToLower(segment)]; ok {
			return true
		}
	}
	return false
}

func (m *gitIgnoreMatcher) ignored(rel string, isDir bool, scope string, includeIgnored bool) (bool, error) {
	if includeIgnored {
		return false, nil
	}
	if rel == scope {
		return false, nil
	}

	rel = filepath.ToSlash(rel)
	scope = filepath.ToSlash(scope)
	segments := strings.Split(rel, "/")
	scopeSegments := []string(nil)
	if scope != "." && scope != "" {
		scopeSegments = strings.Split(scope, "/")
	}
	if len(segments) < len(scopeSegments) {
		return false, nil
	}
	for i := range scopeSegments {
		if segments[i] != scopeSegments[i] {
			return false, nil
		}
	}
	if isGeneratedPath(strings.Join(segments[len(scopeSegments):], "/")) {
		return true, nil
	}
	if rel == "." || rel == "" {
		return false, nil
	}

	parentCount := len(segments) - 1
	ignored := false
	for i := len(scopeSegments); i <= parentCount; i++ {
		baseRel := "."
		if i > 0 {
			baseRel = strings.Join(segments[:i], "/")
		}
		baseAbs := m.root
		if baseRel != "." {
			baseAbs = filepath.Join(m.root, filepath.FromSlash(baseRel))
		}

		rules, err := m.loadRules(baseAbs, baseRel)
		if err != nil {
			return false, err
		}

		targetRel := strings.Join(segments[i:], "/")
		if i == len(segments) {
			targetRel = "."
		}
		for _, rule := range rules {
			if patternMatches(rule, targetRel, isDir) {
				ignored = !rule.negated
			}
		}
	}
	return ignored, nil
}

func (m *gitIgnoreMatcher) loadRules(dirAbs, dirRel string) ([]ignorePattern, error) {
	if rules, ok := m.rules[dirAbs]; ok {
		return rules, nil
	}
	m.rules[dirAbs] = nil

	resolved, rel, err := sandbox.Resolve(m.root, filepath.Join(dirRel, ".gitignore"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("resolve .gitignore in %q: %w", dirRel, err)
	}
	if sandbox.IsBlocked(rel) {
		return nil, nil
	}
	info, err := os.Stat(resolved)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("stat .gitignore in %q: %w", dirRel, err)
	}
	if !info.Mode().IsRegular() || info.Size() > sandbox.MaxFileSize {
		return nil, nil
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return nil, fmt.Errorf("read .gitignore in %q: %w", dirRel, err)
	}

	parsed := parseGitIgnore(string(data))
	m.rules[dirAbs] = parsed
	return parsed, nil
}

func parseGitIgnore(content string) []ignorePattern {
	var rules []ignorePattern
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSuffix(line, "\r")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		rule := ignorePattern{}
		if strings.HasPrefix(line, "!") {
			rule.negated = true
			line = strings.TrimPrefix(line, "!")
		}
		if line == "" {
			continue
		}
		if strings.HasSuffix(line, "/") {
			rule.directoryOnly = true
			line = strings.TrimRight(line, "/")
		}
		if strings.HasPrefix(line, "/") {
			rule.anchored = true
			line = strings.TrimLeft(line, "/")
		}
		if line == "" {
			continue
		}
		rule.pattern = line
		if strings.Contains(line, "/") {
			rule.anchored = true
		}
		rules = append(rules, rule)
	}
	return rules
}

func patternMatches(rule ignorePattern, rel string, isDir bool) bool {
	segments := strings.Split(filepath.ToSlash(rel), "/")
	for i := range segments {
		prefix := strings.Join(segments[:i+1], "/")
		prefixIsDir := i < len(segments)-1 || isDir
		if rule.directoryOnly && !prefixIsDir {
			continue
		}

		if rule.anchored {
			if matchPathGlob(rule.pattern, prefix) {
				return true
			}
			continue
		}

		if !strings.Contains(rule.pattern, "/") {
			matched, err := path.Match(rule.pattern, segments[i])
			if err == nil && matched {
				return true
			}
			continue
		}
		if matchPathGlob(rule.pattern, prefix) {
			return true
		}
	}
	return false
}

func matchPathGlob(pattern, value string) bool {
	patternSegments := strings.Split(pattern, "/")
	valueSegments := strings.Split(value, "/")
	var match func(int, int) bool
	match = func(pi, vi int) bool {
		if pi == len(patternSegments) {
			return vi == len(valueSegments)
		}
		if patternSegments[pi] == "**" {
			if match(pi+1, vi) {
				return true
			}
			return vi < len(valueSegments) && match(pi, vi+1)
		}
		if vi >= len(valueSegments) {
			return false
		}
		ok, err := path.Match(patternSegments[pi], valueSegments[vi])
		return err == nil && ok && match(pi+1, vi+1)
	}
	return match(0, 0)
}
