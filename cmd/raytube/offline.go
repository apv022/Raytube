package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The release builder sets this only when it also supplies the full runtime.
// Source builds retain their original discovery and override behaviour.
var offlineBundle string

func privateTools(exe string, names ...string) (string, error) {
	if !filepath.IsAbs(exe) || strings.ContainsRune(exe, os.PathListSeparator) {
		return "", fmt.Errorf("use an absolute installation path without a path-list separator")
	}
	dir := filepath.Join(filepath.Dir(exe), "runtime", "bin")
	for _, d := range []string{filepath.Dir(dir), dir} {
		info, err := os.Lstat(d)
		if err != nil || !info.IsDir() {
			return "", fmt.Errorf("offline runtime directory missing or linked: %s", d)
		}
	}
	for _, name := range names {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !info.Mode().IsRegular() || info.Mode()&0100 == 0 {
			return "", fmt.Errorf("missing or unusable bundled %s, reinstall the complete package", name)
		}
	}
	return dir, nil
}

// Use only files from the runtime subtree, never the working folder or appdata.
func copyPrivateRuntime(dir, destination string) error {
	tree := os.DirFS(filepath.Dir(dir))
	err := fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return fmt.Errorf("unusable runtime entry %s", name)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return os.CopyFS(filepath.Join(destination, "runtime"), tree)
}
