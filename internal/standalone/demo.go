package standalone

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/raytube"
	"github.com/apv022/raytube/internal/media"
)

// DemoOptions sets up a Demo.
type DemoOptions struct {
	Root      string // data directory (made if missing)
	BasePort  int    // origin public port; mirror public +1, studios +10/+11, RTMP +855; 0 = any free ports
	MediaMTX  string // mediamtx binary ("" = PATH); live is skipped if it is missing
	Publisher string // optional dedicated FFmpeg for the local demo RTMP output
	NoLive    bool
	Seconds   int // clip length
	Logf      func(string, ...any)
	Progress  io.Writer // human progress lines (nil = discard)
}

// Demo is two nodes on loopback: an origin that publishes a generated clip (and a livestream
// when mediamtx is present) and a mirror that follows and mirrors the channel.
type Demo struct {
	Origin, Mirror *Node
	Channel        string
	Video          string
	Stream         string // "" without live
	LiveErr        error  // why live was skipped
	Clip           string
	publisher      *exec.Cmd
	publisherDone  <-chan struct{}
	ffmpeg, rtmp   string
	key            string
}

// WatchURL is the public watch page of the demo video on n.
func (d *Demo) WatchURL(n *Node) string { return n.Public + "/w/" + d.Channel + "/" + d.Video }

// LiveURL is the public live page, "" without live.
func (d *Demo) LiveURL() string {
	if d.Stream == "" || d.LiveErr != nil {
		return ""
	}
	return d.Origin.Public + "/l/" + d.Channel + "/" + d.Stream
}

// StopOrigin closes the origin's public listener (the studio and data stay).
func (d *Demo) StopOrigin() { d.Origin.App.ClosePublic() }

// StopPublisher kills the live publisher (a dropped encoder); StartPublisher starts it again.
func (d *Demo) StopPublisher() {
	if d.publisher != nil && d.publisher.Process != nil {
		_ = d.publisher.Process.Kill()
		<-d.publisherDone
		d.publisher = nil
		d.publisherDone = nil
	}
}

// StartPublisher (re)starts FFmpeg publishing the clip, looped in real time, to the stream.
func (d *Demo) StartPublisher(ctx context.Context) error {
	if d.Stream == "" {
		return errors.New("no stream")
	}
	d.StopPublisher()
	// The demo's own fixture: an argv, never a shell.
	cmd := exec.CommandContext(ctx, d.ffmpeg, "-hide_banner", "-loglevel", "error", "-re", "-stream_loop", "-1", "-i", d.Clip,
		"-c", "copy", "-f", "flv", "rtmp://"+d.rtmp+"/"+d.Stream+"?key="+d.key)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	d.publisher, d.publisherDone = cmd, done
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return nil
}

// Close stops everything.
func (d *Demo) Close() {
	d.StopPublisher()
	if d.Mirror != nil {
		d.Mirror.Stop()
	}
	if d.Origin != nil {
		d.Origin.Stop()
	}
}

// RTMP is the ingest address and the OBS stream key's public part.
func (d *Demo) RTMP() (server, streamKeyPrefix string) { return "rtmp://" + d.rtmp, d.Stream + "?key=" }

// SetupDemo builds the demo. Call Close when done.
func SetupDemo(ctx context.Context, o DemoOptions) (*Demo, error) {
	if o.Seconds <= 0 {
		o.Seconds = 30
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	say := func(f string, a ...any) {
		if o.Progress != nil {
			fmt.Fprintf(o.Progress, f, a...)
		}
	}
	tools, err := media.Detect(ctx)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(o.Root, 0o700); err != nil {
		return nil, err
	}
	port := func(off int) string {
		if o.BasePort == 0 {
			return "127.0.0.1:0"
		}
		return "127.0.0.1:" + strconv.Itoa(o.BasePort+off)
	}
	d := &Demo{Clip: filepath.Join(o.Root, "fixture.mp4"), ffmpeg: tools.FFmpeg}
	if o.Publisher != "" {
		d.ffmpeg = o.Publisher
	}
	say("Generating a %d s test clip with FFmpeg...\n", o.Seconds)
	if err := MakeFixture(ctx, tools.FFmpeg, d.Clip, o.Seconds); err != nil {
		return nil, err
	}
	pre := func(p string) func(string, ...any) { return func(f string, a ...any) { o.Logf(p+": "+f, a...) } }
	if d.Origin, err = StartNode(ctx, raytube.Config{Data: filepath.Join(o.Root, "origin"), Logf: pre("origin"), MediaMTX: o.MediaMTX}, port(10), port(0)); err != nil {
		return nil, err
	}
	if d.Mirror, err = StartNode(ctx, raytube.Config{Data: filepath.Join(o.Root, "mirror"), Logf: pre("mirror")}, port(11), port(1)); err != nil {
		d.Close()
		return nil, err
	}
	fail := func(err error) (*Demo, error) { d.Close(); return nil, err }
	if err := set(d.Origin, map[string]any{"node_name": "origin", "public_url": d.Origin.Public}); err != nil {
		return fail(err)
	}
	if err := set(d.Mirror, map[string]any{"node_name": "mirror", "public_url": d.Mirror.Public}); err != nil {
		return fail(err)
	}
	ch, err := d.Origin.App.CreateChannel("demo", "RayTube Demo", "A test channel made by raytube demo.")
	if err != nil {
		return fail(err)
	}
	d.Channel = ch.ID
	f, err := os.Open(d.Clip)
	if err != nil {
		return fail(err)
	}
	v, err := d.Origin.App.Upload(raytube.NewVideo{Channel: ch.ID, Title: "Test pattern with a tone",
		Description: "A generated clip: colour bars, a moving timer and a 440 Hz tone, with English and Spanish captions.", Visibility: raytube.Public}, f)
	f.Close()
	if err != nil {
		return fail(err)
	}
	d.Video = v.ID
	if _, err := d.Origin.App.SetCaption(v.ID, "en", "English", []byte(DemoCaptions(o.Seconds))); err != nil {
		return fail(err)
	}
	if _, err := d.Origin.App.SetCaption(v.ID, "es", "Español", []byte("1\n00:00:01,000 --> 00:00:04,000\nPrueba de subtítulos.\n")); err != nil {
		return fail(err)
	}
	say("Transcoding")
	start := time.Now()
	if err := WaitFor(ctx, 10*time.Minute, func() (bool, error) {
		for _, x := range d.Origin.App.Videos(ch.ID) {
			if x.ID == v.ID {
				say(".")
				if x.Status == raytube.StatusFailed {
					return false, errors.New("transcode failed: " + x.Error)
				}
				return x.Status == raytube.StatusReady, nil
			}
		}
		return false, nil
	}); err != nil {
		return fail(err)
	}
	say(" ready in %.1f s\n", time.Since(start).Seconds())

	if _, err := d.Mirror.App.Follow(d.Origin.Public+"/c/"+ch.ID, raytube.FollowOptions{Mirror: true}); err != nil {
		return fail(err)
	}
	say("Mirroring")
	start = time.Now()
	probe := d.Mirror.Public + "/c/" + ch.ID + "/v/" + v.ID + "/master.m3u8"
	if err := WaitFor(ctx, 5*time.Minute, func() (bool, error) {
		say(".")
		resp, err := http.Head(probe)
		if err != nil {
			return false, nil
		}
		resp.Body.Close()
		return resp.StatusCode == 200, nil
	}); err != nil {
		return fail(err)
	}
	say(" verified copy on the mirror in %.1f s\n", time.Since(start).Seconds())
	// List the mirror in the channel's signed catalog, so players on the origin's pages can
	// switch to it when the origin stops serving.
	if _, err := d.Origin.App.UpdateChannel(ch.ID, raytube.ChannelPatch{Endpoints: &[]string{d.Mirror.Public}}); err != nil {
		return fail(err)
	}
	if !o.NoLive {
		if err := d.setupLive(ctx, o.MediaMTX, port(855)); err != nil {
			d.LiveErr = err
		} else {
			srv, _ := d.RTMP()
			say("Live: FFmpeg is publishing to %s (OBS works the same way)\n", srv)
		}
	}
	return d, nil
}

func set(n *Node, v map[string]any) error {
	b, _ := json.Marshal(v)
	_, err := n.App.UpdateSettings(b)
	return err
}

func (d *Demo) setupLive(ctx context.Context, mtx, rtmp string) error {
	if mtx == "" {
		mtx = "mediamtx"
	}
	if _, err := exec.LookPath(mtx); err != nil {
		return fmt.Errorf("mediamtx %s not found (install it, or pass --mediamtx PATH)", raytube.MediaMTXVersion)
	}
	if strings.HasSuffix(rtmp, ":0") {
		l, err := freeAddr()
		if err != nil {
			return err
		}
		rtmp = l
	}
	if err := set(d.Origin, map[string]any{"live_ingest": true, "rtmp_listen": rtmp}); err != nil {
		return err
	}
	if err := WaitFor(ctx, 15*time.Second, func() (bool, error) {
		st, _ := d.Origin.App.Status()["live"].(map[string]any)
		return st != nil && st["running"] == true, nil
	}); err != nil {
		return errors.New("mediamtx did not start")
	}
	s, key, err := d.Origin.App.CreateStream(raytube.NewStream{Channel: d.Channel, Title: "Demo livestream", Visibility: raytube.Public,
		Replay: true, Chat: raytube.ChatConfig{Mode: raytube.ChatRegistered, SlowSeconds: 2, RetentionDays: 1}})
	if err != nil {
		return err
	}
	d.Stream, d.key, d.rtmp = s.ID, key, rtmp
	if err := d.StartPublisher(ctx); err != nil {
		return err
	}
	// The child may be running before the listener and the freshly written
	// stream configuration are both ready. Retry only the demo publisher
	// when it exits during startup. Never log its command or stream key.
	retries := 3
	return WaitFor(ctx, 45*time.Second, func() (bool, error) {
		select {
		case <-d.publisherDone:
			if retries == 0 {
				return false, errors.New("demo publisher exited before live ingest was ready")
			}
			retries--
			return false, d.StartPublisher(ctx)
		default:
		}
		for _, x := range d.Origin.App.Streams(d.Channel, "") {
			if x.ID == d.Stream {
				return x.State == raytube.LiveOn, nil
			}
		}
		return false, nil
	})
}

// MakeFixture generates an original test clip: FFmpeg's colour test pattern with a running
// timer and a 440 Hz tone, H.264 and AAC.
func MakeFixture(ctx context.Context, ffmpeg, out string, seconds int) error {
	s := strconv.Itoa(seconds)
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=30:duration="+s,
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration="+s,
		"-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p", "-g", "30",
		"-c:a", "aac", "-b:a", "128k", "-shortest", "-movflags", "+faststart", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("generating the clip: %v: %s", err, strings.TrimSpace(string(b)))
	}
	return nil
}

// DemoCaptions are English captions for the demo clip, as SRT.
func DemoCaptions(seconds int) string {
	var b strings.Builder
	lines := []string{"This is RayTube's demo clip.", "It was made by FFmpeg's test pattern generator.",
		"Seek anywhere: segments load on demand.", "Stop the origin and it keeps playing from the mirror.", "Captions are WebVTT tracks."}
	for i := 0; i*5 < seconds && i*5 < 3600; i++ {
		s := i * 5
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", i+1, srtTime(s), srtTime(s+4)+"", lines[i%len(lines)])
	}
	return b.String()
}

func srtTime(s int) string { return fmt.Sprintf("%02d:%02d:%02d,000", s/3600, s/60%60, s%60) }

// WaitFor polls f each second until it returns true, an error, or max passes.
func WaitFor(ctx context.Context, max time.Duration, f func() (bool, error)) error {
	deadline := time.Now().Add(max)
	for {
		ok, err := f()
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("timed out")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
