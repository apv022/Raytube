package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOfflineToolsArePrivate(t *testing.T) {
	root := filepath.Join(t.TempDir(), "path with spaces")
	bin := filepath.Join(root, "runtime", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(root, "app")
	t.Setenv("PATH", os.TempDir())
	if _, err := privateTools(exe, "probe"); err == nil {
		t.Fatal("accepted absent helper")
	}
	if err := os.WriteFile(filepath.Join(bin, "probe"), []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := privateTools(exe, "probe"); err == nil {
		t.Fatal("accepted non-executable helper")
	}
	if err := os.Chmod(filepath.Join(bin, "probe"), 0700); err != nil {
		t.Fatal(err)
	}
	if d, err := privateTools(exe, "probe"); err != nil || d != bin {
		t.Fatalf("private path: %q %v", d, err)
	}
	if _, err := privateTools("relative", "probe"); err == nil {
		t.Fatal("accepted relative path")
	}
	if err := os.Symlink("probe", filepath.Join(bin, "other")); err == nil {
		if _, err := privateTools(exe, "other"); err == nil {
			t.Fatal("accepted linked helper")
		}
	}
}
