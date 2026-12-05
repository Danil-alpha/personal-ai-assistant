package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestResolve_ValidPath(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "main.go"), "package main")

	abs, rel, err := Resolve(root, "main.go")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if rel != "main.go" {
		t.Fatalf("rel = %q, want main.go", rel)
	}

	want, err := filepath.EvalSymlinks(filepath.Join(root, "main.go"))
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	if abs != want {
		t.Fatalf("abs = %q, want %q", abs, want)
	}
}

func TestResolve_DotResolvesRoot(t *testing.T) {
	root := t.TempDir()

	for _, input := range []string{".", ""} {
		abs, rel, err := Resolve(root, input)
		if err != nil {
			t.Fatalf("Resolve(%q): %v", input, err)
		}
		rootResolved, err := filepath.EvalSymlinks(root)
		if err != nil {
			t.Fatalf("EvalSymlinks root: %v", err)
		}
		if rel != "." {
			t.Fatalf("Resolve(%q) rel = %q, want .", input, rel)
		}
		if abs != rootResolved {
			t.Fatalf("Resolve(%q) abs = %q, want %q", input, abs, rootResolved)
		}
	}
}

func TestResolve_RejectsTraversal(t *testing.T) {
	root := t.TempDir()

	inputs := []string{
		"..",
		filepath.Join("..", "outside.txt"),
		filepath.Join("a", "..", "..", "outside.txt"),
	}
	for _, input := range inputs {
		if _, _, err := Resolve(root, input); err == nil {
			t.Errorf("Resolve(%q): expected error, got nil", input)
		}
	}
}

func TestResolve_RejectsAbsolutePath(t *testing.T) {
	root := t.TempDir()
	absolute := filepath.Join(root, "main.go")

	if _, _, err := Resolve(root, absolute); err == nil {
		t.Fatalf("Resolve(%q): expected error, got nil", absolute)
	}
}

func TestResolve_RejectsNullByte(t *testing.T) {
	root := t.TempDir()
	if _, _, err := Resolve(root, "a\x00b"); err == nil {
		t.Fatal("Resolve with null byte: expected error, got nil")
	}
}

func TestResolve_RejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()

	secret := filepath.Join(outside, "secret.txt")
	writeTestFile(t, secret, "secret")

	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(secret, link); err != nil {
		t.Skipf("symlinks are not supported: %v", err)
	}

	if _, _, err := Resolve(root, "link.txt"); err == nil {
		t.Fatal("Resolve via symlink escape: expected error, got nil")
	}
}

func TestResolve_AllowsSymlinkInsideRoot(t *testing.T) {
	root := t.TempDir()

	target := filepath.Join(root, "real.txt")
	writeTestFile(t, target, "content")

	link := filepath.Join(root, "alias.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are not supported: %v", err)
	}

	_, rel, err := Resolve(root, "alias.txt")
	if err != nil {
		t.Fatalf("Resolve inside symlink: %v", err)
	}
	if rel != "real.txt" {
		t.Fatalf("rel = %q, want real.txt", rel)
	}
}

func TestResolveAllowMissing_ExistingPath(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "x")

	abs, rel, err := ResolveAllowMissing(root, "a.txt")
	if err != nil {
		t.Fatalf("ResolveAllowMissing: %v", err)
	}
	if rel != "a.txt" || filepath.Base(abs) != "a.txt" {
		t.Fatalf("ResolveAllowMissing = %q, %q", abs, rel)
	}
}

func TestResolveAllowMissing_DeepMissingPath(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "exists"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	for _, tc := range []struct{ input, wantRel string }{
		{"new.txt", "new.txt"},
		{"exists/new.txt", "exists/new.txt"},
		{"exists/deep/er/new.txt", "exists/deep/er/new.txt"},
		{"missing/dir/file.txt", "missing/dir/file.txt"},
	} {
		abs, rel, err := ResolveAllowMissing(root, tc.input)
		if err != nil {
			t.Fatalf("ResolveAllowMissing(%q): %v", tc.input, err)
		}
		if rel != tc.wantRel {
			t.Errorf("ResolveAllowMissing(%q) rel = %q, want %q", tc.input, rel, tc.wantRel)
		}
		if !strings.HasPrefix(abs, root) {
			t.Errorf("ResolveAllowMissing(%q) abs = %q outside root", tc.input, abs)
		}
	}
}

func TestResolveAllowMissing_RejectsTraversal(t *testing.T) {
	root := t.TempDir()
	for _, input := range []string{"..", "../outside.txt", "a/../../outside.txt"} {
		if _, _, err := ResolveAllowMissing(root, input); err == nil {
			t.Errorf("ResolveAllowMissing(%q): expected error, got nil", input)
		}
	}
}

func TestResolveAllowMissing_RejectsAbsoluteAndNull(t *testing.T) {
	root := t.TempDir()
	if _, _, err := ResolveAllowMissing(root, filepath.Join(root, "x.txt")); err == nil {
		t.Fatal("absolute path: expected error, got nil")
	}
	if _, _, err := ResolveAllowMissing(root, "a\x00b"); err == nil {
		t.Fatal("null byte: expected error, got nil")
	}
}

func TestIsBlocked(t *testing.T) {
	tests := []struct {
		rel  string
		want bool
	}{
		{"", false},
		{".", false},
		{"README.md", false},
		{"main.go", false},
		{"internal/tools/path.go", false},
		{".gitignore", false},
		{"environment.txt", false},
		{".env", true},
		{".env.local", true},
		{".env.production", true},
		{"config/.env", true},
		{".git", true},
		{".git/config", true},
		{"sub/.ssh/id_rsa", true},
		{".aws/credentials", true},
		{"id_rsa", true},
		{"id_rsa.pub", true},
		{"id_ed25519", true},
		{"server.pem", true},
		{"a/b/private.KEY", true},
		{"store.p12", true},
	}

	for _, tc := range tests {
		if got := IsBlocked(tc.rel); got != tc.want {
			t.Errorf("IsBlocked(%q) = %v, want %v", tc.rel, got, tc.want)
		}
	}
}
