package raytube

import (
	"testing"

	"github.com/apv022/sol/sdk/go/sol"
)

func TestManifestHandlers(t *testing.T) {
	m, err := sol.ParseManifest(ManifestJSON)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{}
	act := sol.NewActions(m)
	a.registerActions(act)
	if miss := act.Missing(); len(miss) > 0 {
		t.Fatalf("actions without a handler: %v", miss)
	}
}
