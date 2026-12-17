package raytube

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Exercise MediaMTX's auth callback, including the query format OBS uses.
func TestPublisherKeyLifecycle(t *testing.T) {
	a, err := New(Config{Data: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ch, err := a.CreateChannel("test", "Test", "")
	if err != nil {
		t.Fatal(err)
	}
	stream, first, err := a.CreateStream(NewStream{Channel: ch.ID, Title: "Key lifecycle"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(action, key string, want int) {
		t.Helper()
		body, err := json.Marshal(authReq{Action: action, Path: stream.ID, Query: "key=" + key, Protocol: "rtmp"})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		a.live.auth(w, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body)))
		if w.Code != want {
			t.Fatalf("%s returned %d, want %d", action, w.Code, want)
		}
	}
	check("publish", "", 401)
	check("publish", "invalid", 401)
	check("publish", first, 200)
	check("read", first, 401)
	check("api", first, 401)
	second, err := a.RotateStreamKey(stream.ID)
	if err != nil {
		t.Fatal(err)
	}
	check("publish", first, 401)
	check("publish", second, 200)
	if err := a.RevokeStreamKey(stream.ID); err != nil {
		t.Fatal(err)
	}
	check("publish", second, 401)
	third, err := a.RotateStreamKey(stream.ID)
	if err != nil {
		t.Fatal(err)
	}
	check("publish", third, 200)
	if _, err := a.StopStream(stream.ID); err != nil {
		t.Fatal(err)
	}
	check("publish", third, 401)
}
