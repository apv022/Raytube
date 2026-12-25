// Package media runs FFmpeg and FFprobe for RayTube: it checks the installed tools, probes
// uploads, and transcodes them into browser-friendly HLS renditions, an MP4 fallback and a
// thumbnail. FFmpeg is an external program the operator installs; RayTube never links it.
//
// Invariants (uploads are untrusted):
//   - Every run is a fixed argument list, never a shell string; upload names never reach argv.
//   - Inputs are read with -protocol_whitelist file and a demuxer RayTube picked from an allow
//     list, so a file can't pull in URLs, playlists or other local files.
//   - Every run is bounded: wall time by context, CPU time, file size, open files and address
//     space by rlimits, and on Linux no network (a fresh user and network namespace).
package media

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Limits bound one FFmpeg or FFprobe run.
type Limits struct {
	Wall     time.Duration // wall-clock time (context deadline)
	CPU      time.Duration // CPU seconds (RLIMIT_CPU)
	FileSize int64         // largest file it may write (RLIMIT_FSIZE)
	Memory   int64         // address space (RLIMIT_AS); 0 = unlimited
	Threads  int           // -threads for encoders
}

// Tools are the FFmpeg programs found on this machine.
type Tools struct {
	FFmpeg   string
	FFprobe  string
	Version  string // first line of ffmpeg -version
	Encoder  string // the H.264 encoder used: libx264 or libopenh264
	AAC      bool
	GPL      bool   // the build was configured with --enable-gpl (libx264 is GPL)
	Sandbox  string // "netns" when runs have no network, else why not
	SelfExec string // this program, re-run as the rlimit wrapper
}

// ErrNoFFmpeg means FFmpeg or FFprobe is missing or unusable.
var ErrNoFFmpeg = errors.New("ffmpeg and ffprobe are required: install them from your distribution (for example `apt install ffmpeg` or `pacman -S ffmpeg`)")

// Detect finds ffmpeg and ffprobe (on PATH, or RAYTUBE_FFMPEG / RAYTUBE_FFPROBE) and checks
// the encoders RayTube needs.
func Detect(ctx context.Context) (*Tools, error) {
	t := &Tools{}
	var err error
	if t.FFmpeg, err = look("RAYTUBE_FFMPEG", "ffmpeg"); err != nil {
		return nil, ErrNoFFmpeg
	}
	if t.FFprobe, err = look("RAYTUBE_FFPROBE", "ffprobe"); err != nil {
		return nil, ErrNoFFmpeg
	}
	out, err := quick(ctx, t.FFmpeg, "-hide_banner", "-version")
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", ErrNoFFmpeg, err)
	}
	t.Version, _, _ = strings.Cut(string(out), "\n")
	t.GPL = strings.Contains(string(out), "--enable-gpl")
	enc, err := quick(ctx, t.FFmpeg, "-hide_banner", "-encoders")
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", ErrNoFFmpeg, err)
	}
	for _, name := range []string{"libx264", "libopenh264"} {
		if regexp.MustCompile(`(?m)^ V\S* ` + name + ` `).Match(enc) {
			t.Encoder = name
			break
		}
	}
	t.AAC = regexp.MustCompile(`(?m)^ A\S* aac `).Match(enc)
	if t.Encoder == "" || !t.AAC {
		return nil, errors.New("this ffmpeg has no H.264 encoder (libx264 or libopenh264) or no AAC encoder; install a full ffmpeg build")
	}
	if self, err := os.Executable(); err == nil {
		t.SelfExec = self
	}
	t.Sandbox = sandboxProbe()
	return t, nil
}

func look(env, name string) (string, error) {
	if p := os.Getenv(env); p != "" {
		return exec.LookPath(p)
	}
	return exec.LookPath(name)
}

func quick(ctx context.Context, prog string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, prog, args...).Output()
}

// Demuxers RayTube accepts for uploads, by the format_name ffprobe reports.
var allowedFormats = map[string]string{
	"mov,mp4,m4a,3gp,3g2,mj2": "mov",
	"matroska,webm":           "matroska",
	"avi":                     "avi",
	"mpegts":                  "mpegts",
	"ogg":                     "ogg",
	"flv":                     "flv",
}

const formatWhitelist = "mov,matroska,webm,avi,mpegts,ogg,flv"

// Probe is what RayTube needs to know about an upload.
type Probe struct {
	Demuxer  string  `json:"demuxer"`
	Duration float64 `json:"duration"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	FPS      float64 `json:"fps"`
	VCodec   string  `json:"vcodec"`
	HasAudio bool    `json:"has_audio"`
	ACodec   string  `json:"acodec,omitempty"`
	// Start and End cut the input to that range, in seconds of the original (End 0: to the end).
	// Duration is then the length of the cut.
	Start float64 `json:"start,omitempty"`
	End   float64 `json:"end,omitempty"`
}

// Cut returns a copy of p limited to start..end of the file it describes.
func (p Probe) Cut(start, end float64) (*Probe, error) {
	if end <= 0 || end > p.Duration {
		end = p.Duration
	}
	if start < 0 || end-start < 1 {
		return nil, errors.New("keep at least one second of the video")
	}
	p.Start, p.End, p.Duration = start, end, end-start
	return &p, nil
}

// ProbeFile inspects path (an upload in quarantine) and refuses anything that is not a single
// video in an allowed container.
func (t *Tools) ProbeFile(ctx context.Context, path string, lim Limits) (*Probe, error) {
	out, err := t.run(ctx, lim, t.FFprobe, []string{"-v", "error", "-protocol_whitelist", "file",
		"-format_whitelist", formatWhitelist, "-show_entries",
		"format=format_name,duration:stream=codec_type,codec_name,width,height,avg_frame_rate,duration:stream_side_data=rotation",
		"-of", "json", "file:" + path}, "")
	if err != nil {
		return nil, fmt.Errorf("not a playable video (%s)", firstLine(out, err))
	}
	var r struct {
		Format struct {
			Name     string `json:"format_name"`
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			Type     string `json:"codec_type"`
			Codec    string `json:"codec_name"`
			Width    int    `json:"width"`
			Height   int    `json:"height"`
			Rate     string `json:"avg_frame_rate"`
			Duration string `json:"duration"`
			Side     []struct {
				Rotation float64 `json:"rotation"`
			} `json:"side_data_list"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, errors.New("ffprobe output not understood")
	}
	p := &Probe{Demuxer: allowedFormats[r.Format.Name]}
	if p.Demuxer == "" {
		return nil, fmt.Errorf("container %q is not accepted (use MP4, MOV, MKV, WebM, AVI, MPEG-TS, Ogg or FLV)", r.Format.Name)
	}
	p.Duration, _ = strconv.ParseFloat(r.Format.Duration, 64)
	for _, s := range r.Streams {
		switch s.Type {
		case "video":
			if p.VCodec != "" || s.Codec == "mjpeg" || s.Codec == "png" {
				continue // cover art or a second video stream: ignored
			}
			p.VCodec, p.Width, p.Height = s.Codec, s.Width, s.Height
			p.FPS = parseRate(s.Rate)
			for _, sd := range s.Side {
				// Phones store portrait video sideways with a rotation; FFmpeg turns it upright.
				if r := int(math.Abs(sd.Rotation)) % 180; r > 45 && r < 135 {
					p.Width, p.Height = p.Height, p.Width
				}
			}
			if p.Duration == 0 {
				p.Duration, _ = strconv.ParseFloat(s.Duration, 64)
			}
		case "audio":
			if !p.HasAudio {
				p.HasAudio, p.ACodec = true, s.Codec
			}
		}
	}
	if p.VCodec == "" || p.Width < 16 || p.Height < 16 || p.Width > 8192 || p.Height > 8192 {
		return nil, errors.New("no usable video stream")
	}
	if p.Duration <= 0 {
		return nil, errors.New("unknown duration")
	}
	if p.FPS <= 0 || p.FPS > 240 {
		p.FPS = 30
	}
	return p, nil
}

func parseRate(s string) float64 {
	a, b, ok := strings.Cut(s, "/")
	if !ok {
		f, _ := strconv.ParseFloat(s, 64)
		return f
	}
	n, _ := strconv.ParseFloat(a, 64)
	d, _ := strconv.ParseFloat(b, 64)
	if d == 0 {
		return 0
	}
	return n / d
}

// Ladder is the rendition heights RayTube may make, top first, with video kbit/s.
var Ladder = []struct{ Height, Kbps int }{{1080, 5000}, {720, 2800}, {480, 1400}, {360, 800}, {240, 400}}

// PlanRenditions picks at most max heights not above the source (always at least one).
func PlanRenditions(srcHeight, max int) []int {
	var out []int
	for _, l := range Ladder {
		if l.Height <= srcHeight && len(out) < max {
			out = append(out, l.Height)
		}
	}
	if len(out) == 0 {
		h := srcHeight &^ 1
		out = []int{h}
	}
	return out
}

func kbpsFor(h int) int {
	for _, l := range Ladder {
		if h >= l.Height {
			return l.Kbps
		}
	}
	return 300
}

// Output is one finished rendition.
type Output struct {
	Height, Width, Bandwidth int
	Playlist                 string // relative to the video directory
}

// Transcode makes an HLS rendition of src at height into dir/r<height><suffix>/ (index.m3u8 and
// 4 s MPEG-TS segments). progress gets the fraction done. Segments are cached forever by
// browsers, so a video whose file is replaced needs a new suffix.
func (t *Tools) Transcode(ctx context.Context, src string, p *Probe, dir string, height int, suffix string, lim Limits, progress func(float64)) (Output, error) {
	sub := fmt.Sprintf("r%d%s", height, suffix)
	if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
		return Output{}, err
	}
	kbps := kbpsFor(height)
	akbps := 128
	if height <= 360 {
		akbps = 96
	}
	args := t.inputArgs(src, p)
	args = append(args, "-map", "0:v:0", "-map", "0:a:0?", "-sn", "-dn", "-map_metadata", "-1",
		"-vf", fmt.Sprintf("scale=-2:%d:flags=bicubic,format=yuv420p", height))
	args = append(args, t.videoArgs(kbps, lim.Threads)...)
	args = append(args, "-c:a", "aac", "-b:a", fmt.Sprintf("%dk", akbps), "-ac", "2", "-ar", "48000",
		"-f", "hls", "-hls_time", "4", "-hls_playlist_type", "vod", "-hls_list_size", "0",
		"-hls_segment_type", "mpegts", "-hls_flags", "independent_segments",
		"-hls_segment_filename", filepath.Join(dir, sub, "seg_%04d.ts"),
		"-progress", "pipe:1", "-nostats", filepath.Join(dir, sub, "index.m3u8"))
	if _, err := t.runProgress(ctx, lim, args, p.Duration, progress); err != nil {
		return Output{}, err
	}
	w := evenWidth(p.Width, p.Height, height)
	return Output{Height: height, Width: w, Bandwidth: (kbps + akbps) * 1100, Playlist: sub + "/index.m3u8"}, nil
}

// MP4 makes a progressive, fast-start MP4 at height (for players without HLS or MSE).
func (t *Tools) MP4(ctx context.Context, src string, p *Probe, out string, height int, lim Limits, progress func(float64)) error {
	args := t.inputArgs(src, p)
	args = append(args, "-map", "0:v:0", "-map", "0:a:0?", "-sn", "-dn", "-map_metadata", "-1",
		"-vf", fmt.Sprintf("scale=-2:%d:flags=bicubic,format=yuv420p", height))
	args = append(args, t.videoArgs(kbpsFor(height), lim.Threads)...)
	args = append(args, "-c:a", "aac", "-b:a", "96k", "-ac", "2", "-ar", "48000",
		"-movflags", "+faststart", "-f", "mp4", "-progress", "pipe:1", "-nostats", out)
	_, err := t.runProgress(ctx, lim, args, p.Duration, progress)
	return err
}

// Thumbnail writes a 640 px wide JPEG frame from at seconds into src.
func (t *Tools) Thumbnail(ctx context.Context, src string, p *Probe, at float64, out string, lim Limits) error {
	args := []string{"-hide_banner", "-nostdin", "-y", "-protocol_whitelist", "file", "-ss", fmt.Sprintf("%.2f", p.Start+at),
		"-f", p.Demuxer, "-i", "file:" + src, "-map", "0:v:0", "-frames:v", "1", "-map_metadata", "-1",
		"-vf", "scale=640:-2,format=yuvj420p", "-q:v", "4", "-f", "image2", "-c:v", "mjpeg", out}
	_, err := t.run(ctx, lim, t.FFmpeg, args, "")
	return err
}

// Image re-encodes an uploaded still (a creator's thumbnail) to a clean 640 px wide JPEG,
// which also drops any metadata. Only PNG, JPEG and WebP are read.
func (t *Tools) Image(ctx context.Context, src, out string, lim Limits) error {
	return t.Picture(ctx, src, out, "scale='min(1280,iw)':-2", lim)
}

// Avatar crops an uploaded picture to a 256 px square JPEG.
func (t *Tools) Avatar(ctx context.Context, src, out string, lim Limits) error {
	return t.Picture(ctx, src, out, "crop='min(iw,ih)':'min(iw,ih)',scale=256:256", lim)
}

// Banner crops an uploaded picture to a 1600x400 JPEG.
func (t *Tools) Banner(ctx context.Context, src, out string, lim Limits) error {
	return t.Picture(ctx, src, out, "scale=1600:400:force_original_aspect_ratio=increase,crop=1600:400", lim)
}

// Picture re-encodes an uploaded PNG, JPEG or WebP to a JPEG through filter.
func (t *Tools) Picture(ctx context.Context, src, out, filter string, lim Limits) error {
	b := make([]byte, 12)
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	_, _ = f.Read(b)
	f.Close()
	var demux string
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG")):
		demux = "png_pipe"
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		demux = "jpeg_pipe"
	case bytes.HasPrefix(b, []byte("RIFF")) && string(b[8:12]) == "WEBP":
		demux = "webp_pipe"
	default:
		return errors.New("thumbnail must be PNG, JPEG or WebP")
	}
	args := []string{"-hide_banner", "-nostdin", "-y", "-protocol_whitelist", "file", "-f", demux, "-i", "file:" + src,
		"-frames:v", "1", "-map_metadata", "-1", "-vf", filter + ",format=yuvj420p",
		"-q:v", "4", "-f", "image2", "-c:v", "mjpeg", out}
	_, err = t.run(ctx, lim, t.FFmpeg, args, "")
	return err
}

func (t *Tools) inputArgs(src string, p *Probe) []string {
	args := []string{"-hide_banner", "-nostdin", "-y", "-protocol_whitelist", "file"}
	if p.Start > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", p.Start))
	}
	if p.End > 0 {
		args = append(args, "-t", fmt.Sprintf("%.3f", p.End-p.Start))
	}
	return append(args, "-f", p.Demuxer, "-i", "file:"+src)
}

// Sheet is a finished storyboard: one JPEG of small frames, Cols across.
type Sheet struct {
	Interval                   float64
	Count, Cols, Width, Height int
}

// Storyboard writes one JPEG of up to 100 small frames taken at even intervals from src (a file
// this package made), for the preview over the seek bar.
func (t *Tools) Storyboard(ctx context.Context, src string, p *Probe, out string, lim Limits) (Sheet, error) {
	s := Sheet{Cols: 10, Interval: max(1, p.Duration/100)}
	s.Count = max(1, min(100, int(p.Duration/s.Interval)))
	s.Width, s.Height = 160, max(2, (160*p.Height/max(p.Width, 1))&^1)
	if s.Height > 284 {
		s.Height = 284
		s.Width = max(2, (284*p.Width/p.Height)&^1)
	}
	rows := (s.Count + s.Cols - 1) / s.Cols
	args := []string{"-hide_banner", "-nostdin", "-y", "-protocol_whitelist", "file", "-f", "mov", "-i", "file:" + src,
		"-map", "0:v:0", "-frames:v", "1", "-map_metadata", "-1",
		"-vf", fmt.Sprintf("fps=1/%.4f:start_time=0,scale=%d:%d,tile=%dx%d,format=yuvj420p", s.Interval, s.Width, s.Height, s.Cols, rows),
		"-q:v", "6", "-f", "image2", "-c:v", "mjpeg", out}
	_, err := t.run(ctx, lim, t.FFmpeg, args, "")
	return s, err
}

func (t *Tools) videoArgs(kbps, threads int) []string {
	if threads <= 0 {
		threads = 2
	}
	a := []string{"-c:v", t.Encoder, "-b:v", fmt.Sprintf("%dk", kbps), "-maxrate", fmt.Sprintf("%dk", kbps*3/2),
		"-bufsize", fmt.Sprintf("%dk", kbps*2), "-force_key_frames", "expr:gte(t,n_forced*2)",
		"-threads", strconv.Itoa(threads)}
	if t.Encoder == "libx264" {
		a = append(a, "-preset", "veryfast", "-profile:v", "main", "-sc_threshold", "0")
	}
	return a
}

func evenWidth(w, h, height int) int {
	if h == 0 {
		return 0
	}
	x := (w*height + h/2) / h
	return x &^ 1
}

func (t *Tools) runProgress(ctx context.Context, lim Limits, args []string, duration float64, progress func(float64)) ([]byte, error) {
	var stdout bytes.Buffer
	cmd, cancel, err := t.command(ctx, lim, t.FFmpeg, args)
	if err != nil {
		return nil, err
	}
	defer cancel()
	pr, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr capped
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(pr)
	for sc.Scan() {
		line := sc.Text()
		stdout.WriteString(line + "\n")
		if v, ok := strings.CutPrefix(line, "out_time_us="); ok && progress != nil && duration > 0 {
			us, _ := strconv.ParseFloat(v, 64)
			progress(min(us/1e6/duration, 1))
		}
	}
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("ffmpeg failed: %s", firstLine(stderr.Bytes(), err))
	}
	return stdout.Bytes(), nil
}

func (t *Tools) run(ctx context.Context, lim Limits, prog string, args []string, _ string) ([]byte, error) {
	cmd, cancel, err := t.command(ctx, lim, prog, args)
	if err != nil {
		return nil, err
	}
	defer cancel()
	var stderr capped
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return stderr.Bytes(), err
	}
	return out, nil
}

// capped keeps the last 8 KiB of a stream (FFmpeg's stderr), enough for an error message.
type capped struct{ b []byte }

func (c *capped) Write(p []byte) (int, error) {
	c.b = append(c.b, p...)
	if len(c.b) > 8192 {
		c.b = c.b[len(c.b)-8192:]
	}
	return len(p), nil
}

func (c *capped) Bytes() []byte { return c.b }

func firstLine(out []byte, err error) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" {
			if len(s) > 200 {
				s = s[:200]
			}
			return s
		}
	}
	if err != nil {
		return err.Error()
	}
	return "unknown error"
}
