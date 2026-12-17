package raytube

import (
	"bytes"
	"context"
	"net/http"
	"testing"
	"time"
)

func TestIndexDiscoversVerifiedOptInChannel(t *testing.T) {
	origin := startNode(t, t.TempDir())
	directory := startNode(t, t.TempDir())
	viewer := startNode(t, t.TempDir())
	if code, _, _ := get(t, directory.pub+"/index.json"); code != http.StatusNotFound {
		t.Fatalf("directory should be opt-in: HTTP %d", code)
	}
	settings(t, directory, map[string]any{"serve_index": true})
	settings(t, viewer, map[string]any{"index_peers": []string{directory.pub}})

	selected, err := origin.CreateChannel("verified", "Verified channel", "")
	if err != nil {
		t.Fatal(err)
	}
	unlisted, err := origin.CreateChannel("notlisted", "Operator-only channel", "")
	if err != nil {
		t.Fatal(err)
	}
	on := true
	if _, err := origin.UpdateChannel(selected.ID, ChannelPatch{Index: &on}); err != nil {
		t.Fatal(err)
	}
	v := upload(t, origin, selected.ID, "Discoverable clip", Public, nil)
	waitReady(t, origin, v.ID)
	for _, ch := range []string{selected.ID, unlisted.ID} {
		if _, err := directory.Follow(origin.pub+"/c/"+ch, FollowOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	waitUntil(t, 10*time.Second, "signed catalogs on the directory", func() bool {
		catalogs := directory.knownCatalogs()
		return catalogs[selected.ID] != nil && catalogs[unlisted.ID] != nil
	})
	code, body, _ := get(t, directory.pub+"/index.json")
	if code != http.StatusOK || !bytes.Contains(body, []byte(selected.ID)) || bytes.Contains(body, []byte(unlisted.ID)) {
		t.Fatalf("index should list only opted-in channels: HTTP %d %s", code, body)
	}
	if code, body, _ := get(t, viewer.pub+"/api/search?q=discoverable"); code != http.StatusOK || bytes.Contains(body, []byte(v.ID)) {
		t.Fatalf("viewer indexed the video before refresh: HTTP %d %s", code, body)
	}
	if n, err := viewer.RefreshIndex(context.Background()); err != nil || n != 1 {
		t.Fatalf("expected one verified catalog, got %d: %v", n, err)
	}
	if code, body, _ := get(t, viewer.pub+"/api/search?q=discoverable"); code != http.StatusOK || !bytes.Contains(body, []byte(v.ID)) {
		t.Fatalf("cannot discover verified catalog: HTTP %d %s", code, body)
	}
	if code, _, _ := get(t, viewer.pub+"/api/channel/"+unlisted.ID); code != http.StatusNotFound {
		t.Fatalf("non-opt-in catalog ended up on viewer: HTTP %d", code)
	}
	if code, _, _ := get(t, viewer.pub+"/c/"+selected.ID+"/v/"+v.ID+"/master.m3u8"); code == http.StatusOK {
		t.Fatal("discovery unexpectedly mirrors media")
	}
}
