package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apv022/raytube"
)

func TestPairingBoundary(t *testing.T) {
	never := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("request reached Studio") })
	for _, tc := range []struct{ allow, device, self, agent string }{
		{"", "laptop", "1", ""},
		{"laptop", "other", "1", ""},
		{"laptop", "laptop", "", ""},
		{"laptop", "laptop", "1", "agent"},
	} {
		r := httptest.NewRequest("GET", studioStream, nil)
		r.Header.Set("Upgrade", "sol-stream")
		r.Header.Set("Sol-Device", tc.device)
		r.Header.Set("Sol-Person", "person")
		r.Header.Set("Sol-Self", tc.self)
		r.Header.Set("Sol-Agent", tc.agent)
		w := httptest.NewRecorder()
		pairedHost(never, tc.allow).ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("unexpected upgrade status %d", w.Code)
		}
	}
	h := http.Header{}
	for _, name := range []string{"Sol-Device", "Sol-Self", "Sol-Agent", "Sol-Person", "Sol-Dry-Run", "Authorization", "Cookie", "Proxy-Authorization", "Referer", "Origin"} {
		h.Set(name, "untrusted")
	}
	h.Set("Range", "bytes=0-9")
	stripPrivate(h)
	if len(h) != 1 || h.Get("Range") != "bytes=0-9" {
		t.Fatal("private headers passed through or media range lost")
	}
}

func TestStudioActionsStayPrivate(t *testing.T) {
	a, err := raytube.New(raytube.Config{Data: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []http.Handler{a.PublicHandler(), a.StudioHandler()} {
		for _, path := range []string{"/api/studio-action/raytube.channels", studioStream, "/watch", "/studio"} {
			method := "GET"
			if path == "/api/studio-action/raytube.channels" {
				method = "POST"
			}
			r := httptest.NewRequest(method, path, nil)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 403 && w.Code != 404 && w.Code != 405 {
				t.Errorf("%s returned %d", path, w.Code)
			}
		}
	}
}

// The gate on the host reaches RayTube only over the private socket, and hands on which device asks.
func TestStudioGateSocket(t *testing.T) {
	data := filepath.Join(t.TempDir(), strings.Repeat("a-deep-folder/", 9)) // longer than a socket address may be
	if err := os.MkdirAll(data, 0700); err != nil {
		t.Fatal(err)
	}
	studio := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { // RayTube's own check stands here
		if r.Header.Get("Sol-Device") != "laptop" {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte("studio " + r.URL.Path))
	})
	call := func(device string) (int, string) {
		r := httptest.NewRequest("GET", "/studio", nil)
		r.Header.Set("Sol-Self", "1")
		r.Header.Set("Sol-Person", "me")
		r.Header.Set("Sol-Device", device)
		w := httptest.NewRecorder()
		gateProxy(data).ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	if code, _ := call("laptop"); code != 503 {
		t.Errorf("with RayTube stopped: %d", code)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := serveGateSocket(ctx, data, true, studio); err != nil {
		t.Fatal(err)
	}
	if code, body := call("laptop"); code != 200 || body != "studio /studio" {
		t.Errorf("allowed device: %d %q", code, body)
	}
	if code, _ := call("other"); code != 403 {
		t.Errorf("another device: %d", code)
	}
	for path, want := range map[string]os.FileMode{studioSocket(data): 0600, filepath.Dir(studioSocket(data)): 0700} {
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: %v %v", filepath.Base(path), st, err)
		}
	}
	if code, _ := call(""); code != 403 {
		t.Errorf("no device: %d", code)
	}
	cancel()
	if err := serveGateSocket(context.Background(), data, false, studio); err != nil {
		t.Fatal(err)
	}
	if code, _ := call("laptop"); code != 503 {
		t.Errorf("after the device was removed: %d", code)
	}
}
