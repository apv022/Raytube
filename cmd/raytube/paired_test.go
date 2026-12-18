package main

import (
	"net/http"
	"net/http/httptest"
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
