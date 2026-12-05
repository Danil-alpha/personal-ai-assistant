package sandbox

import (
	"fmt"
	"path/filepath"
	"strings"
)

const (
	MaxFileSize   = 256 * 1024
	MaxDirEntries = 500
)

var blockedDirSegments = map[string]struct{}{
	".git":   {},
	".ssh":   {},
	".aws":   {},
	".gnupg": {},
}

var blockedExactNames = map[string]struct{}{
	".env":      {},
	".netrc":    {},
	".npmrc":    {},
	".pgpass":   {},
	".pypirc":   {},
	".htpasswd": {},
}

var blockedNamePrefixes = []string{
	"id_rsa",
	"id_dsa",
	"id_ecdsa",
	"id_ed25519",
}

var blockedExtensions = []string{
	".pem",
	".key",
	".p12",
	".pfx",
}

// Resolve проверяет, что userPath находится внутри sandbox-корня root,
// и возвращает абсолютный и относительный (от root) пути.
func Resolve(root, userPath string) (string, string, error) {
	if strings.ContainsRune(userPath, '\x00') {
		return "", "", fmt.Errorf("path contains null byte")
	}
	if userPath == "" {
		userPath = "."
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", "", fmt.Errorf("resolve workspace root: %w", err)
	}
	rootResolved, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", "", fmt.Errorf("resolve workspace root symlinks: %w", err)
	}

	if filepath.IsAbs(userPath) || filepath.VolumeName(userPath) != "" {
		return "", "", fmt.Errorf("absolute or device path is not allowed: %q", userPath)
	}

	clean := filepath.Clean(userPath)
	if escapesRoot(clean) {
		return "", "", fmt.Errorf("path escapes workspace: %q", userPath)
	}

	full := filepath.Join(rootResolved, clean)
	resolved, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", "", err
	}

	rel, err := filepath.Rel(rootResolved, resolved)
	if err != nil {
		return "", "", fmt.Errorf("resolve relative path: %w", err)
	}
	if filepath.IsAbs(rel) || escapesRoot(rel) {
		return "", "", fmt.Errorf("path escapes workspace: %q", userPath)
	}

	return resolved, rel, nil
}

func escapesRoot(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// IsBlocked сообщает, указывает ли относительный путь на чувствительный файл,
// который инструментам запрещено читать и показывать.
func IsBlocked(rel string) bool {
	if rel == "" || rel == "." {
		return false
	}

	for _, segment := range strings.Split(filepath.ToSlash(rel), "/") {
		if segment == "" || segment == "." || segment == ".." {
			continue
		}
		if _, ok := blockedDirSegments[strings.ToLower(segment)]; ok {
			return true
		}
	}

	base := strings.ToLower(filepath.Base(rel))
	if _, ok := blockedExactNames[base]; ok {
		return true
	}
	if strings.HasPrefix(base, ".env.") {
		return true
	}

	for _, prefix := range blockedNamePrefixes {
		if base == prefix || strings.HasPrefix(base, prefix+".") || strings.HasPrefix(base, prefix+"_") {
			return true
		}
	}

	for _, ext := range blockedExtensions {
		if strings.HasSuffix(base, ext) {
			return true
		}
	}

	return false
}
