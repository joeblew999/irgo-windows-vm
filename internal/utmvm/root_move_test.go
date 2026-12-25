package utmvm

import (
	"os"
	"path/filepath"
	"testing"
)

// The data folder of the tool's old name is moved, and an existing new one is
// never touched.
func TestOldDataFolderIsMovedOnce(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	support := filepath.Join(home, "Library", "Application Support")
	old := filepath.Join(support, oldRootName)
	write := func(dir, body string) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "golden.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(old, "first")
	root := appRoot()
	if b, err := os.ReadFile(filepath.Join(root, "golden.json")); err != nil || string(b) != "first" {
		t.Fatalf("not moved: %q, %v", b, err)
	}
	write(old, "second")
	appRoot()
	if b, _ := os.ReadFile(filepath.Join(root, "golden.json")); string(b) != "first" {
		t.Fatalf("an existing folder was replaced: %q", b)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("the old folder went though the new one existed: %v", err)
	}
}
