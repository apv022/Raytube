package raytube

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSolWatchLauncher(t *testing.T) {
	a, err := New(Config{Data: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		private, self bool
		path          string
		code          int
		want, absent  string
	}{
		{true, true, "/", 200, `href="/studio"`, "RayTube Studio</title>"},
		{true, false, "/", 403, "", "Search, or paste a RayTube link"},
		{true, true, "/studio", 200, "RayTube Studio</title>", "Search, or paste a RayTube link"},
		{true, false, "/studio", 403, "", "RayTube Studio</title>"},
		{true, true, "/api/home", 200, "", "RayTube Studio</title>"},
		{true, true, "/watch-later", 200, `data-sol-watch`, "RayTube Studio</title>"},
		{true, true, "/playlists", 200, `data-sol-watch`, "RayTube Studio</title>"},
		{true, false, "/playlists", 403, "", "Search, or paste a RayTube link"},
		{false, false, "/playlists", 200, "Search, or paste a RayTube link", `data-sol-watch`},
		{true, false, "/watch-later", 403, "", "Search, or paste a RayTube link"},
		{false, false, "/watch-later", 200, "Search, or paste a RayTube link", `data-sol-watch`},
		{true, true, "/w/sample/video", 200, "Search, or paste a RayTube link", "RayTube Studio</title>"},
		{false, false, "/", 200, "Search, or paste a RayTube link", `href="/studio"`},
		{false, false, "/studio", 404, "", "RayTube Studio</title>"},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, c.path, nil)
		if c.self {
			r.Header.Set("Sol-Self", "1")
		}
		w := httptest.NewRecorder()
		h := a.PublicHandler()
		if c.private {
			h = a.StudioHandler()
		}
		h.ServeHTTP(w, r)
		if w.Code != c.code || (c.want != "" && !strings.Contains(w.Body.String(), c.want)) || (c.absent != "" && strings.Contains(w.Body.String(), c.absent)) {
			t.Errorf("%+v: got status %d", c, w.Code)
		}
	}
}

func TestSolWatchPublishedMedia(t *testing.T) {
	n := startNode(t, t.TempDir())
	ch, err := n.CreateChannel("watch", "Watch", "")
	if err != nil {
		t.Fatal(err)
	}
	pub := upload(t, n, ch.ID, "Watch fixture", Public, nil)
	prv := upload(t, n, ch.ID, "Private fixture", Private, nil)
	waitReady(t, n, pub.ID)
	waitReady(t, n, prv.ID)
	handler := n.StudioHandler()
	for _, c := range []struct {
		self bool
		id   string
		code int
	}{
		{true, pub.ID, 206}, {false, pub.ID, 403}, {true, prv.ID, 404},
	} {
		req := httptest.NewRequest(http.MethodGet, "/c/"+ch.ID+"/v/"+c.id+"/video.mp4", nil)
		if c.self {
			req.Header.Set("Sol-Self", "1")
		}
		req.Header.Set("Range", "bytes=100-199")
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != c.code || (c.code == 206 && rr.Body.Len() != 100) {
			t.Errorf("%+v: code %d, len %d", c, rr.Code, rr.Body.Len())
		}
	}
}
