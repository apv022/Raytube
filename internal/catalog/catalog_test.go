package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func sample(t *testing.T) (*Catalog, []byte) {
	t.Helper()
	k, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	man := []byte(`{"type":"raytube.video","v":1,"channel":"","video":"aaaaaaaaaaaaaaaa"}`)
	sum := sha256.Sum256(man)
	c := &Catalog{Seq: 1, Issued: time.Now().UTC(), Profile: Profile{Handle: "ray", Name: "Ray"},
		Endpoints: []string{"http://example.onion/"},
		Videos: []Entry{{ID: "aaaaaaaaaaaaaaaa", Title: "Hello", Kind: "vod",
			Manifest: File{Path: "manifest.json", SHA256: hex.EncodeToString(sum[:])}}}}
	if err := c.Sign(k); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(c)
	return c, raw
}

func TestSignVerifyTamper(t *testing.T) {
	c, raw := sample(t)
	got, err := Parse(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Channel != c.Channel || !ValidChannelID(got.Channel) {
		t.Fatal("channel id")
	}
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	m["videos"].([]any)[0].(map[string]any)["title"] = "Evil"
	bad, _ := json.Marshal(m)
	if _, err := Parse(bad, time.Now()); err == nil {
		t.Fatal("tampered catalog accepted")
	}
	m["unknown"] = 1
	bad, _ = json.Marshal(m)
	if _, err := Parse(bad, time.Now()); err == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestTrackerReplay(t *testing.T) {
	k, _ := NewKey()
	mk := func(seq uint64, name string) *Catalog {
		c := &Catalog{Seq: seq, Issued: time.Now(), Profile: Profile{Handle: "ray", Name: name}}
		if err := c.Sign(k); err != nil {
			t.Fatal(err)
		}
		return c
	}
	tr := NewTracker(nil)
	two := mk(2, "a")
	if n, err := tr.Accept(two); !n || err != nil {
		t.Fatal(n, err)
	}
	if n, err := tr.Accept(two); n || err != nil {
		t.Fatal("same copy", n, err)
	}
	if _, err := tr.Accept(mk(2, "b")); !errors.Is(err, ErrEquivocation) {
		t.Fatal(err)
	}
	if _, err := tr.Accept(mk(1, "a")); !errors.Is(err, ErrReplay) {
		t.Fatal(err)
	}
	if n, err := tr.Accept(mk(3, "a")); !n || err != nil {
		t.Fatal(n, err)
	}
	tr2 := NewTracker(tr.Snapshot())
	if _, err := tr2.Accept(mk(2, "a")); !errors.Is(err, ErrReplay) {
		t.Fatal("snapshot lost state")
	}
}

func TestSafePath(t *testing.T) {
	for _, p := range []string{"r720/seg_001.ts", "master.m3u8", "captions/en.vtt"} {
		if !SafePath(p) {
			t.Fatal(p)
		}
	}
	for _, p := range []string{"", "../x", "/etc/passwd", "a/../../b", "a//b", "a\\b", "a b", "./a"} {
		if SafePath(p) {
			t.Fatal("accepted", p)
		}
	}
}

func TestManifestDigest(t *testing.T) {
	m := Manifest{Type: "raytube.video", V: 1, Channel: "c", Video: "v", Master: "master.m3u8",
		Files: []File{{Path: "master.m3u8", SHA256: hex.EncodeToString(make([]byte, 32)), Size: 1}}}
	raw, _ := json.Marshal(m)
	sum := sha256.Sum256(raw)
	if _, err := ParseManifest(raw, hex.EncodeToString(sum[:]), "c", "v"); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseManifest(append(raw, ' '), hex.EncodeToString(sum[:]), "c", "v"); err == nil {
		t.Fatal("changed manifest accepted")
	}
	if _, err := ParseManifest(raw, hex.EncodeToString(sum[:]), "c", "other"); err == nil {
		t.Fatal("manifest of another video accepted")
	}
}
