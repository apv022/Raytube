package raytube

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apv022/raytube/internal/media"
)

// These tests run the publish, play and mirror slice through the same code paths as the
// studio and the public listener, with real FFmpeg (skipped if it is missing).

func TestMain(m *testing.M) {
	media.MaybeSandbox()
	os.Exit(m.Run())
}

type node struct {
	*App
	pub string
}

func startNode(t *testing.T, dir string) *node {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	a, err := New(Config{Data: dir, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	addr, err := a.ServePublic("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	n := &node{App: a, pub: "http://" + addr}
	settings(t, n, map[string]any{"public_url": n.pub, "node_name": filepath.Base(dir)})
	t.Cleanup(a.Stop)
	return n
}

func settings(t *testing.T, n *node, v map[string]any) {
	t.Helper()
	b, _ := json.Marshal(v)
	if _, err := n.UpdateSettings(b); err != nil {
		t.Fatal(err)
	}
}

var clipPath string

// clip is an original 6 s test clip (FFmpeg's test pattern and a tone), made once.
var clipMu sync.Mutex // parallel tests share the clip

func clip(t *testing.T) string {
	clipMu.Lock()
	defer clipMu.Unlock()
	t.Helper()
	if clipPath != "" {
		return clipPath
	}
	dir, err := os.MkdirTemp("", "raytube-clip-")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "clip.mp4")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=30:duration=6",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=6", "-c:v", "libx264", "-preset", "ultrafast", "-g", "30", "-c:a", "aac", "-shortest", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v %s", err, b)
	}
	clipPath = out
	return out
}

func upload(t *testing.T, n *node, ch, title, vis string, at *time.Time) *Video {
	t.Helper()
	f, err := os.Open(clip(t))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	v, err := n.Upload(NewVideo{Channel: ch, Title: title, Visibility: vis, PublishAt: at}, f)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func waitReady(t *testing.T, n *node, id string) Video {
	t.Helper()
	var last Video
	waitUntil(t, 3*time.Minute, "video "+id+" ready", func() bool {
		for _, v := range n.Videos("") {
			if v.ID == id {
				last = v
				if v.Status == StatusFailed {
					t.Fatalf("transcode failed: %s", v.Error)
				}
				return v.Status == StatusReady
			}
		}
		return false
	})
	return last
}

func waitUntil(t *testing.T, max time.Duration, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(max)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func get(t *testing.T, url string, hdr ...string) (int, []byte, http.Header) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, nil
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b, resp.Header
}

func catalogHas(t *testing.T, n *node, ch, vid string) bool {
	code, b, _ := get(t, n.pub+"/c/"+ch+"/catalog.json")
	return code == 200 && bytes.Contains(b, []byte(vid))
}

func TestPublishPlaySeekVisibility(t *testing.T) {
	n := startNode(t, t.TempDir())
	ch, err := n.CreateChannel("test", "Test", "")
	if err != nil {
		t.Fatal(err)
	}
	pub := upload(t, n, ch.ID, "Public clip", Public, nil)
	unl := upload(t, n, ch.ID, "Unlisted clip", Unlisted, nil)
	prv := upload(t, n, ch.ID, "Private clip", Private, nil)
	// Nothing unfinished is announced or served.
	if catalogHas(t, n, ch.ID, pub.ID) {
		t.Fatal("catalog lists a video that is still processing")
	}
	if code, _, _ := get(t, n.pub+"/c/"+ch.ID+"/v/"+pub.ID+"/manifest.json"); code == 200 {
		t.Fatal("unfinished video served")
	}
	v := waitReady(t, n, pub.ID)
	waitReady(t, n, unl.ID)
	waitReady(t, n, prv.ID)
	if v.Duration < 5 || v.Width == 0 {
		t.Fatalf("probe: %+v", v)
	}
	if !catalogHas(t, n, ch.ID, pub.ID) {
		t.Fatal("public video not in the catalog")
	}
	base := n.pub + "/c/" + ch.ID + "/v/" + pub.ID + "/"
	code, master, _ := get(t, base+"master.m3u8")
	if code != 200 || !bytes.Contains(master, []byte("#EXT-X-STREAM-INF")) {
		t.Fatalf("master playlist: %d %s", code, master)
	}
	code, body, h := get(t, base+"video.mp4", "Range", "bytes=100-199")
	if code != 206 || len(body) != 100 || !strings.HasPrefix(h.Get("Content-Range"), "bytes 100-199/") {
		t.Fatalf("Range: %d len %d %q", code, len(body), h.Get("Content-Range"))
	}
	if code, _, _ := get(t, base+"thumb.jpg"); code != 200 {
		t.Fatalf("thumbnail: %d", code)
	}
	// Paths outside the manifest are refused.
	if code, _, _ := get(t, base+"..%2F..%2Fstate.json"); code == 200 {
		t.Fatal("served a file outside the video")
	}
	// Unlisted: playable by link, never listed.
	if catalogHas(t, n, ch.ID, unl.ID) {
		t.Fatal("unlisted video in the public catalog")
	}
	if code, _, _ := get(t, n.pub+"/c/"+ch.ID+"/v/"+unl.ID+"/master.m3u8"); code != 200 {
		t.Fatalf("unlisted by link: %d", code)
	}
	// Private: never on the public listener.
	if catalogHas(t, n, ch.ID, prv.ID) {
		t.Fatal("private video in the catalog")
	}
	for _, p := range []string{"/c/" + ch.ID + "/v/" + prv.ID + "/master.m3u8", "/api/video/" + ch.ID + "/" + prv.ID} {
		if code, _, _ := get(t, n.pub+p); code == 200 {
			t.Fatalf("private video served at %s", p)
		}
	}
	// Search finds the public one only.
	_, sr, _ := get(t, n.pub+"/api/search?q=clip")
	if !bytes.Contains(sr, []byte(pub.ID)) || bytes.Contains(sr, []byte(prv.ID)) || bytes.Contains(sr, []byte(unl.ID)) {
		t.Fatalf("search: %s", sr)
	}
	// The public listener takes no writes outside open chat rooms.
	resp, err := http.Post(n.pub+"/api/upload", "video/mp4", strings.NewReader("x"))
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode < 400 {
			t.Fatalf("public upload answered %d", resp.StatusCode)
		}
	}
}

func TestScheduledPublish(t *testing.T) {
	n := startNode(t, t.TempDir())
	ch, _ := n.CreateChannel("sched", "Sched", "")
	at := time.Now().Add(8 * time.Second)
	v := upload(t, n, ch.ID, "Later", Public, &at)
	waitReady(t, n, v.ID)
	if time.Now().Before(at) && catalogHas(t, n, ch.ID, v.ID) {
		t.Fatal("announced before its time")
	}
	waitUntil(t, 30*time.Second, "scheduled publish", func() bool { return catalogHas(t, n, ch.ID, v.ID) })
	if time.Now().Before(at) {
		t.Fatal("published early")
	}
}

func TestJobsSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	a, err := New(Config{Data: dir, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	ch, _ := a.CreateChannel("restart", "Restart", "")
	f, _ := os.Open(clip(t))
	v, err := a.Upload(NewVideo{Channel: ch.ID, Title: "Interrupted", Visibility: Public}, f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	a.Stop() // mid-job, or before it started
	n := startNode(t, dir)
	waitReady(t, n, v.ID)
	if !catalogHas(t, n, ch.ID, v.ID) {
		t.Fatal("not announced after the restart")
	}
}

func TestQuota(t *testing.T) {
	n := startNode(t, t.TempDir())
	settings(t, n, map[string]any{"max_upload_bytes": 1000})
	ch, _ := n.CreateChannel("quota", "Quota", "")
	f, _ := os.Open(clip(t))
	defer f.Close()
	if _, err := n.Upload(NewVideo{Channel: ch.ID, Title: "Too big", Visibility: Public}, f); err == nil {
		t.Fatal("upload over the limit was accepted")
	}
	if left, _ := os.ReadDir(filepath.Join(n.cfg.Data, "upload")); len(left) != 0 {
		t.Fatalf("a refused upload left files: %v", left)
	}
}

func TestMirrorWithdrawAndOriginDown(t *testing.T) {
	origin := startNode(t, t.TempDir())
	mirror := startNode(t, t.TempDir())
	ch, _ := origin.CreateChannel("mirrored", "Mirrored", "")
	keep := upload(t, origin, ch.ID, "Stays", Public, nil)
	drop := upload(t, origin, ch.ID, "Goes", Public, nil)
	waitReady(t, origin, keep.ID)
	waitReady(t, origin, drop.ID)
	if _, err := mirror.Follow(origin.pub+"/c/"+ch.ID, FollowOptions{Mirror: true}); err != nil {
		t.Fatal(err)
	}
	on := func(n *node, vid string) bool {
		code, _, _ := get(t, n.pub+"/c/"+ch.ID+"/v/"+vid+"/master.m3u8")
		return code == 200
	}
	waitUntil(t, time.Minute, "mirror copies", func() bool { return on(mirror, keep.ID) && on(mirror, drop.ID) })
	// The copy is byte for byte the origin's.
	_, a, _ := get(t, origin.pub+"/c/"+ch.ID+"/v/"+keep.ID+"/video.mp4")
	_, b, _ := get(t, mirror.pub+"/c/"+ch.ID+"/v/"+keep.ID+"/video.mp4")
	if len(a) == 0 || !bytes.Equal(a, b) {
		t.Fatal("mirror copy differs")
	}
	// Search on the mirror sees the followed catalog.
	if _, sr, _ := get(t, mirror.pub+"/api/search?q=stays"); !bytes.Contains(sr, []byte(keep.ID)) {
		t.Fatalf("mirror search: %s", sr)
	}
	// A withdrawal reaches the mirror, which drops its copy.
	if err := origin.DeleteVideo(drop.ID); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, time.Minute, "withdrawal on the mirror", func() bool { return !on(mirror, drop.ID) })
	// The origin goes down; the mirror still serves.
	origin.ClosePublic()
	if on(origin, keep.ID) {
		t.Fatal("origin still serving")
	}
	if !on(mirror, keep.ID) {
		t.Fatal("mirror stopped serving when the origin went down")
	}
	code, _, _ := get(t, mirror.pub+"/c/"+ch.ID+"/v/"+keep.ID+"/video.mp4", "Range", "bytes=0-99")
	if code != 206 {
		t.Fatalf("mirror Range: %d", code)
	}
}

func TestMoveKeepsChannelID(t *testing.T) {
	a := startNode(t, t.TempDir())
	ch, _ := a.CreateChannel("mover", "Mover", "")
	v := upload(t, a, ch.ID, "Moved video", Public, nil)
	waitReady(t, a, v.ID)
	var buf bytes.Buffer
	if err := a.ExportChannel(ch.ID, &buf); err != nil {
		t.Fatal(err)
	}
	b := startNode(t, t.TempDir())
	got, err := b.ImportChannel(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != ch.ID {
		t.Fatalf("moved channel has ID %s, want %s", got.ID, ch.ID)
	}
	// The new node signs with the same key and a higher sequence, so followers accept it.
	if got.Seq <= ch.Seq {
		t.Fatalf("sequence did not advance: %d -> %d", ch.Seq, got.Seq)
	}
	if !catalogHas(t, b, ch.ID, v.ID) {
		// Media came along: the moved video is listed and plays on the new node.
		t.Fatal("moved video missing from the new node's catalog")
	}
	if code, _, _ := get(t, b.pub+"/c/"+ch.ID+"/v/"+v.ID+"/master.m3u8"); code != 200 {
		t.Fatalf("moved video: %d", code)
	}
}

func TestImportNodeLocalPrivateClip(t *testing.T) {
	n := startNode(t, t.TempDir())
	ch, err := n.CreateChannel("imports", "Imports", "")
	if err != nil {
		t.Fatal(err)
	}
	nv := NewVideo{Channel: ch.ID, Title: "Imported original clip", Visibility: "private"}
	if _, err := n.ImportFile(nv, t.TempDir()); err == nil {
		t.Fatal("import accepted a directory")
	}
	if _, err := n.ImportFile(nv, filepath.Join(t.TempDir(), "missing.mp4")); err == nil {
		t.Fatal("import accepted a missing file")
	}
	if len(n.Videos("")) != 0 {
		t.Fatal("failed import created a video")
	}
	source := clip(t)
	before, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	v, err := n.ImportFile(nv, source)
	if err != nil {
		t.Fatal(err)
	}
	ready := waitReady(t, n, v.ID)
	if ready.Title != nv.Title || ready.Visibility != "private" {
		t.Fatalf("import lost metadata: title=%q visibility=%q", ready.Title, ready.Visibility)
	}
	if catalogHas(t, n, ch.ID, v.ID) {
		t.Fatal("private import appeared in the public catalog")
	}
	after, err := os.ReadFile(source)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("import modified the source: %v", err)
	}
}
