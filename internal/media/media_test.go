package media

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	MaybeSandbox()
	os.Exit(m.Run())
}

var testLim = Limits{Wall: 2 * time.Minute, CPU: 2 * time.Minute, FileSize: 200 << 20, Threads: 2}

func tools(t *testing.T) *Tools {
	t.Helper()
	tl, err := Detect(context.Background())
	if err != nil {
		t.Skip("ffmpeg not installed:", err)
	}
	return tl
}

// fixture makes an original 6 s 640x360 test clip (FFmpeg's testsrc2 + sine): redistributable.
func fixture(t *testing.T, dir string) string {
	t.Helper()
	out := filepath.Join(dir, "clip.mp4")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=30:duration=6",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=6", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-shortest", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v %s", err, b)
	}
	return out
}

func TestDetectAndSandbox(t *testing.T) {
	tl := tools(t)
	if tl.Encoder == "" || !tl.AAC {
		t.Fatal("encoders not found")
	}
	t.Logf("ffmpeg: %s encoder=%s gpl=%v sandbox=%s", tl.Version, tl.Encoder, tl.GPL, tl.Sandbox)
}

func TestNoNetworkInSandbox(t *testing.T) {
	tl := tools(t)
	if tl.Sandbox != "netns" {
		t.Skip("sandbox:", tl.Sandbox)
	}
	// ffmpeg itself refuses to read http: (protocol whitelist), so check the namespace directly:
	// inside it only "lo" exists.
	out, err := tl.run(context.Background(), testLim, "/bin/cat", []string{"/proc/net/dev"}, "")
	if err != nil {
		t.Fatal(err, string(out))
	}
	for _, ln := range strings.Split(string(out), "\n")[2:] {
		name, _, _ := strings.Cut(strings.TrimSpace(ln), ":")
		if name != "" && name != "lo" {
			t.Fatalf("interface %q visible in sandbox", name)
		}
	}
}

func TestProbeTranscode(t *testing.T) {
	tl := tools(t)
	dir := t.TempDir()
	src := fixture(t, dir)
	p, err := tl.ProbeFile(context.Background(), src, testLim)
	if err != nil {
		t.Fatal(err)
	}
	if p.Width != 640 || p.Height != 360 || !p.HasAudio || p.Duration < 5.5 {
		t.Fatalf("probe %+v", p)
	}
	hs := PlanRenditions(p.Height, 3)
	if len(hs) != 2 || hs[0] != 360 || hs[1] != 240 {
		t.Fatalf("plan %v", hs)
	}
	var last float64
	o, err := tl.Transcode(context.Background(), src, p, dir, 240, "", testLim, func(f float64) { last = f })
	if err != nil {
		t.Fatal(err)
	}
	if last < 0.9 || o.Width != 426 {
		t.Fatalf("progress %v width %d", last, o.Width)
	}
	pl, _ := os.ReadFile(filepath.Join(dir, o.Playlist))
	if !strings.Contains(string(pl), "#EXT-X-ENDLIST") || !strings.Contains(string(pl), "seg_0000.ts") {
		t.Fatalf("playlist:\n%s", pl)
	}
	if err := tl.MP4(context.Background(), src, p, filepath.Join(dir, "v.mp4"), 240, testLim, nil); err != nil {
		t.Fatal(err)
	}
	if err := tl.Thumbnail(context.Background(), src, p, 1, filepath.Join(dir, "t.jpg"), testLim); err != nil {
		t.Fatal(err)
	}
	if err := tl.Image(context.Background(), filepath.Join(dir, "t.jpg"), filepath.Join(dir, "t2.jpg"), testLim); err != nil {
		t.Fatal(err)
	}
}

func TestProbeRejects(t *testing.T) {
	tl := tools(t)
	dir := t.TempDir()
	// An HLS playlist pointing elsewhere must not be accepted or followed.
	m3u := filepath.Join(dir, "evil.mp4")
	os.WriteFile(m3u, []byte("#EXTM3U\n#EXTINF:1,\nhttp://127.0.0.1:1/x.ts\n#EXTINF:1,\n/etc/passwd\n"), 0o600)
	if _, err := tl.ProbeFile(context.Background(), m3u, testLim); err == nil {
		t.Fatal("playlist accepted")
	}
	txt := filepath.Join(dir, "x.mkv")
	os.WriteFile(txt, []byte("hello"), 0o600)
	if _, err := tl.ProbeFile(context.Background(), txt, testLim); err == nil {
		t.Fatal("text accepted")
	}
}

func TestTimeLimit(t *testing.T) {
	tl := tools(t)
	lim := testLim
	lim.Wall = 300 * time.Millisecond
	start := time.Now()
	_, err := tl.run(context.Background(), lim, "/bin/sleep", []string{"10"}, "")
	if err == nil || time.Since(start) > 7*time.Second {
		t.Fatalf("not killed: %v after %v", err, time.Since(start))
	}
}

func TestCaptions(t *testing.T) {
	srt := "1\r\n00:00:01,000 --> 00:00:02,500\r\n<b>Hello</b> & <script>x</script>\r\n\r\n2\r\n00:00:03,000 --> 00:00:04,000\r\nWorld\r\n"
	cues, err := ParseCaptions([]byte(srt))
	if err != nil || len(cues) != 2 || cues[0].Start != 1000 || cues[0].End != 2500 {
		t.Fatalf("%v %+v", err, cues)
	}
	v := string(WriteVTT(cues))
	if !strings.HasPrefix(v, "WEBVTT") || strings.Contains(v, "<") || !strings.Contains(v, "Hello &amp; x") {
		t.Fatalf("vtt:\n%s", v)
	}
	again, err := ParseCaptions([]byte(v))
	if err != nil || len(again) != 2 || again[0].Text[0] != "Hello & x" {
		t.Fatalf("roundtrip %v %+v", err, again)
	}
	if _, err := ParseCaptions([]byte("nonsense")); err == nil {
		t.Fatal("accepted nonsense")
	}
	if !ValidLang("pt-BR") || ValidLang("../x") {
		t.Fatal("lang")
	}
}
