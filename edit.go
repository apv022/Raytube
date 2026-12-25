package raytube

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/raytube/internal/catalog"
	"github.com/apv022/raytube/internal/media"
)

// Editing a published video: replace its file, trim it, or take its thumbnail from a frame. The
// finished version keeps playing until the new one is ready, and links stay the same.

func (a *App) origPath(id string) string { return a.path("upload", id+".orig") }

// TrimVideo keeps only start..end seconds of a video. It works from the kept original when there
// is one, and otherwise from the best published rendition (which loses a little quality).
func (a *App) TrimVideo(id string, start, end float64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	v, err := a.editableLocked(id)
	if err != nil {
		return err
	}
	if end <= 0 || end > v.Duration {
		end = v.Duration
	}
	if start < 0 || end-start < 1 || start == 0 && end == v.Duration {
		return errf("bad_request", "choose a start and end inside the video, at least one second apart")
	}
	a.editJobLocked(v, &Job{Kind: "trim", Start: start, End: end})
	return nil
}

func (a *App) editableLocked(id string) (*Video, error) {
	v := a.st.Videos[id]
	if v == nil {
		return nil, errf("not_found", "no such video")
	}
	if v.Status != StatusReady {
		return nil, errf("conflict", "wait until the video is ready")
	}
	if v.Working != "" {
		return nil, errf("conflict", "a %s of this video is still running", v.Working)
	}
	return v, nil
}

func (a *App) editJobLocked(v *Video, j *Job) {
	v.Working, v.Error, v.Progress = j.Kind, "", 0
	j.ID, j.Video, j.State, j.Created = randHex(8), v.ID, "queued", a.now().UTC()
	a.st.Jobs = append(a.st.Jobs, j)
	a.save()
	a.studioEvent("video", v)
	a.kick()
}

// replaceFile swaps in a finished upload (at part) as the new file of video id.
func (a *App) replaceFile(id, part string, size int64) (*Video, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v, err := a.editableLocked(id)
	if err != nil {
		return nil, err
	}
	if err := os.Rename(part, a.srcPath(id)); err != nil {
		return nil, err
	}
	v.SrcBytes = size
	a.editJobLocked(v, &Job{Kind: "replace"})
	out := *v
	return &out, nil
}

// joinRendition writes the best published rendition of v to dst as one MPEG-TS file.
func (a *App) joinRendition(v *Video, dst string) error {
	dir := a.path("media", v.Channel, v.ID)
	m, _, ok := manifests.get(filepath.Join(dir, "manifest.json"))
	if !ok || len(m.Renditions) == 0 {
		return errors.New("the published files are missing")
	}
	segs, err := playlistSegments(filepath.Join(dir, filepath.FromSlash(m.Renditions[0].Playlist)))
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	for _, s := range segs {
		in, err := os.Open(s.path)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		in.Close()
		if err != nil {
			return err
		}
	}
	return out.Close()
}

type segment struct {
	path       string
	start, dur float64
}

// playlistSegments reads one of this node's own media playlists.
func playlistSegments(p string) ([]segment, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []segment
	at, dur := 0.0, 0.0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		ln := strings.TrimSpace(sc.Text())
		if d, ok := strings.CutPrefix(ln, "#EXTINF:"); ok {
			dur, _ = strconv.ParseFloat(strings.TrimSuffix(d, ","), 64)
		} else if ln != "" && !strings.HasPrefix(ln, "#") && catalog.SafePath(ln) {
			out = append(out, segment{path: filepath.Join(filepath.Dir(p), ln), start: at, dur: dur})
			at += dur
		}
	}
	if len(out) == 0 {
		return nil, errors.New("empty playlist")
	}
	return out, sc.Err()
}

// ThumbnailAt makes the frame at seconds the video's thumbnail.
func (a *App) ThumbnailAt(id string, at float64) (*Video, error) {
	if a.tools == nil {
		return nil, errf("unavailable", "FFmpeg is not installed")
	}
	a.mu.Lock()
	v, err := a.editableLocked(id)
	if err != nil {
		a.mu.Unlock()
		return nil, err
	}
	vc := *v
	a.mu.Unlock()
	if at < 0 || at >= vc.Duration {
		return nil, errf("bad_request", "that time is outside the video")
	}
	dir := a.path("media", vc.Channel, id)
	m, _, ok := manifests.get(filepath.Join(dir, "manifest.json"))
	if !ok || len(m.Renditions) == 0 {
		return nil, errf("conflict", "the published files are missing")
	}
	segs, err := playlistSegments(filepath.Join(dir, filepath.FromSlash(m.Renditions[0].Playlist)))
	if err != nil {
		return nil, err
	}
	s := segs[0]
	for _, x := range segs {
		if x.start <= at {
			s = x
		}
	}
	lim := media.Limits{Wall: 30 * time.Second, CPU: 30 * time.Second, FileSize: 20 << 20, Threads: 1}
	out := a.path("upload", id+".thumb.jpg")
	// Segments keep the timestamps of the whole video, and -ss counts from the first one.
	if err := a.tools.Thumbnail(context.Background(), s.path, &media.Probe{Demuxer: "mpegts"}, min(at-s.start, max(0, s.dur-0.1)), out, lim); err != nil {
		return nil, errf("bad_request", "%v", err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if v = a.st.Videos[id]; v == nil {
		os.Remove(out)
		return nil, errf("not_found", "no such video")
	}
	v.CustomThumb = true
	err = a.refreshFilesLocked(v)
	cp := *v
	return &cp, err
}

// cutChapters moves chapters to the clock of a trimmed video.
func cutChapters(in []catalog.Chapter, start, end float64) []catalog.Chapter {
	var out []catalog.Chapter
	for _, c := range in {
		if c.At >= end {
			break
		}
		if c.At <= start {
			out = []catalog.Chapter{{At: 0, Title: c.Title}}
			continue
		}
		c.At -= start
		out = append(out, c)
	}
	return out
}
