package raytube

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestStartupSweepsOnlyPriorScratch(t *testing.T) {
	// A portable data path is a literal name, never a glob for sibling profiles.
	parent := t.TempDir()
	root := filepath.Join(parent, "profile[ab]")
	app, err := New(Config{Data: root})
	if err != nil {
		t.Fatal(err)
	}
	stale := []string{app.path("upload", "old.part"), app.path("upload", "old.thumb.in"), app.path(".restore-aborted")}
	keep := []string{app.path("upload", "original.src"), app.path("upload", "pending.resume"), app.path("upload", "pending.partial.json"), filepath.Join(parent, "profilea", ".restore-sibling")}
	for _, p := range append(stale, keep...) {
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer app.Stop()
	for _, p := range stale {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("%s not removed during startup: %v", p, err)
		}
	}
	// A new upload cannot be mistaken for a previous process's work after Start returns.
	active := app.path("upload", "now.part")
	if err := os.WriteFile(active, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, p := range append(keep, active) {
		if b, err := os.ReadFile(p); err != nil || string(b) != "fixture" {
			t.Fatalf("lost %s: %v", p, err)
		}
	}
}
