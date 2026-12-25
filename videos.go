package raytube

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/apv022/raytube/internal/catalog"
	"github.com/apv022/raytube/internal/media"
)

// NewVideo is what a creator gives with an upload.
type NewVideo struct {
	Channel     string     `json:"channel"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Visibility  string     `json:"visibility"`
	PublishAt   *time.Time `json:"publish_at"`
	Source      string     `json:"-"`
	Details
}

func validVisibility(v string) bool { return v == Public || v == Unlisted || v == Private }

// usageLocked is the bytes a channel uses ("" = the whole node, mirrors included).
func (a *App) usageLocked(channel string) int64 {
	var n int64
	for _, v := range a.st.Videos {
		if channel == "" || v.Channel == channel {
			n += v.Bytes + v.OrigBytes
			if v.Status == StatusQueued || v.Status == StatusProcessing || v.Working != "" {
				n += v.SrcBytes
			}
		}
	}
	if channel == "" {
		for _, r := range a.st.Remotes {
			n += r.Bytes
		}
	}
	return n
}

// roomLocked is how many more bytes channel may take under the channel and node quotas.
func (a *App) roomLocked(channel string) int64 {
	s := a.st.Settings
	q := s.ChannelQuota
	if c := a.st.Channels[channel]; c != nil && c.Quota > 0 {
		q = c.Quota
	}
	room := q - a.usageLocked(channel)
	if n := s.NodeQuota - a.usageLocked(""); n < room {
		room = n
	}
	// Processing needs working space too: never take the last gigabyte of the disk.
	if f := diskFree(a.cfg.Data); f >= 0 && f-diskReserve < room {
		room = f - diskReserve
	}
	if room < 0 {
		room = 0
	}
	return room
}

// diskReserve is the free space uploads and mirrors leave alone.
const diskReserve = 1 << 30

// checkNew validates what comes with an upload before any byte of it is stored.
func (a *App) checkNew(nv *NewVideo) error {
	if nv.Visibility == "" {
		nv.Visibility = Private
	}
	if !validVisibility(nv.Visibility) {
		return errf("bad_request", "visibility must be public, unlisted or private")
	}
	if err := checkText(nv.Title, 1, 120, "title"); err != nil {
		return err
	}
	if err := checkText(nv.Description, 0, 5000, "description"); err != nil {
		return err
	}
	if err := nv.Details.apply(&Video{}); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if c := a.st.Channels[nv.Channel]; c == nil || c.Closed {
		return errf("not_found", "no such channel")
	}
	return nil
}

// Upload stores an original video read from r (at most the upload and quota limits) in
// quarantine and queues it for processing. The upload's own name is never used on disk.
func (a *App) Upload(nv NewVideo, r io.Reader) (*Video, error) {
	if err := a.checkNew(&nv); err != nil {
		return nil, err
	}
	a.mu.Lock()
	limit := min(a.st.Settings.MaxUpload, a.roomLocked(nv.Channel))
	a.mu.Unlock()
	if limit <= 0 {
		return nil, errf("quota", "this channel is out of storage")
	}
	id := catalog.NewVideoID()
	part := a.path("upload", id+".part")
	f, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(f, io.LimitReader(r, limit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(part)
		return nil, fmt.Errorf("upload: %w", err)
	}
	if n > limit {
		os.Remove(part)
		return nil, errf("quota", "upload is larger than the %s this channel may take", humanBytes(limit))
	}
	if n == 0 {
		os.Remove(part)
		return nil, errf("bad_request", "empty upload")
	}
	if err := os.Rename(part, a.srcPath(id)); err != nil {
		return nil, err
	}
	return a.queueVideo(id, nv, n, "vod")
}

func (a *App) srcPath(id string) string { return a.path("upload", id+".src") }

func (a *App) queueVideo(id string, nv NewVideo, size int64, kind string) (*Video, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := &Video{ID: id, Channel: nv.Channel, Title: strings.TrimSpace(nv.Title), Description: nv.Description,
		Visibility: nv.Visibility, Status: StatusQueued, Kind: kind, Created: a.now().UTC(), SrcBytes: size,
		Captions: []Caption{}, Source: nv.Source}
	if err := nv.Details.apply(v); err != nil {
		return nil, err
	}
	if nv.PublishAt != nil && nv.PublishAt.After(a.now()) {
		t := nv.PublishAt.UTC()
		v.PublishAt = &t
	}
	a.st.Videos[id] = v
	a.st.Jobs = append(a.st.Jobs, &Job{ID: randHex(8), Kind: "transcode", Video: id, State: "queued", Created: a.now().UTC()})
	a.save()
	a.studioEvent("video", v)
	a.kick()
	a.logf("video %s queued (%s)", id, humanBytes(size))
	out := *v
	return &out, nil
}

// ImportFile queues a local file (CLI and agents; owner only) as an upload.
func (a *App) ImportFile(nv NewVideo, path string) (*Video, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errf("bad_request", "cannot open %s", filepath.Base(path))
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, errf("bad_request", "not a regular file")
	}
	return a.Upload(nv, f)
}

func (a *App) kick() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *App) studioEvent(typ string, v any) {
	b, _ := json.Marshal(v)
	a.bus.publish("studio", event{Type: typ, Data: b})
}

// worker runs queued media jobs one at a time until Stop.
func (a *App) worker() {
	defer a.wg.Done()
	for {
		j := a.nextJob()
		if j == nil {
			select {
			case <-a.ctx.Done():
				return
			case <-a.wake:
				continue
			}
		}
		a.runJob(j)
		a.kick()
	}
}

func (a *App) nextJob() *Job {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tools == nil || a.ctx.Err() != nil {
		return nil
	}
	for _, j := range a.st.Jobs {
		if j.State == "queued" {
			j.State = "running"
			j.Started = a.now().UTC()
			j.Attempts++
			if v := a.st.Videos[j.Video]; v != nil {
				if v.ManifestSHA == "" { // otherwise the finished version keeps playing meanwhile
					v.Status = StatusProcessing
				}
				v.Progress = 0
			}
			a.save()
			return j
		}
	}
	return nil
}

func (a *App) limits() media.Limits {
	s := a.st.Settings
	wall := time.Duration(s.JobTimeoutMin) * time.Minute
	return media.Limits{Wall: wall, CPU: wall * time.Duration(max(s.JobThreads, 1)), FileSize: 8 << 30,
		Memory: 0, Threads: s.JobThreads}
}

func (a *App) runJob(j *Job) {
	a.mu.Lock()
	v := a.st.Videos[j.Video]
	var vc Video
	if v != nil {
		vc = *v
	}
	lim := a.limits()
	maxR := a.st.Settings.MaxRenditions
	a.mu.Unlock()
	if v == nil {
		a.finishJob(j, errors.New("video deleted"))
		return
	}
	var err error
	if j.Kind == "fetch" {
		err = a.fetchImport(&vc, j)
	}
	if err == nil {
		err = a.transcode(&vc, lim, maxR, j)
	}
	if a.ctx.Err() != nil {
		// Stopping: leave the job queued so it runs again after a restart.
		a.mu.Lock()
		j.State, j.Step = "queued", "interrupted"
		if v := a.st.Videos[j.Video]; v != nil && v.ManifestSHA == "" {
			v.Status = StatusQueued
		}
		a.save()
		a.mu.Unlock()
		return
	}
	a.finishJob(j, err)
}

func (a *App) finishJob(j *Job, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	j.Finished = a.now().UTC()
	v := a.st.Videos[j.Video]
	if err != nil {
		j.State, j.Error = "failed", err.Error()
		if v != nil {
			if v.ManifestSHA == "" {
				v.Status, v.Error = StatusFailed, err.Error()
			} else { // the version people watch is untouched
				v.Error = v.Working + " failed: " + err.Error()
				os.Remove(a.srcPath(v.ID))
			}
			v.Working = ""
			a.studioEvent("video", v)
		}
		a.logf("job %s failed: %v", j.ID, err)
	} else {
		j.State, j.Step = "done", ""
	}
	// Keep the last 200 finished jobs.
	var keep []*Job
	done := 0
	for i := len(a.st.Jobs) - 1; i >= 0; i-- {
		x := a.st.Jobs[i]
		if x.State == "done" || x.State == "failed" {
			done++
			if done > 200 {
				continue
			}
		}
		keep = append([]*Job{x}, keep...)
	}
	a.st.Jobs = keep
	a.save()
}

func (a *App) setStep(j *Job, step string, frac float64) {
	a.mu.Lock()
	j.Step = step
	if v := a.st.Videos[j.Video]; v != nil {
		v.Progress = frac
		a.studioEvent("progress", map[string]any{"id": v.ID, "progress": frac, "step": step})
	}
	a.mu.Unlock()
}

// transcode turns the quarantined original of v into the published file set.
func (a *App) transcode(v *Video, lim media.Limits, maxR int, j *Job) error {
	ctx := a.ctx
	src := a.srcPath(v.ID)
	fromOrig := false
	if j.Kind == "trim" {
		if _, err := os.Stat(a.origPath(v.ID)); err == nil {
			src, fromOrig = a.origPath(v.ID), true
		} else if err := a.joinRendition(v, src); err != nil {
			return err
		}
	}
	if _, err := os.Stat(src); err != nil {
		return errors.New("original is missing")
	}
	// A new version gets new file names: browsers and mirrors may keep the old ones for good.
	suffix := ""
	if v.ManifestSHA != "" {
		suffix = "-" + randHex(3)
	}
	a.setStep(j, "probing", 0)
	plim := lim
	plim.Wall = time.Minute
	p, err := a.tools.ProbeFile(ctx, src, plim)
	if err != nil {
		return err
	}
	cutAt := 0.0
	if j.Kind == "trim" {
		if fromOrig {
			cutAt = v.CutStart
		}
		if p, err = p.Cut(cutAt+j.Start, cutAt+j.End); err != nil {
			return err
		}
	}
	heights := media.PlanRenditions(p.Height, maxR)
	dir := a.path("media", v.Channel)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	work := filepath.Join(dir, v.ID+".work")
	os.RemoveAll(work)
	if err := os.MkdirAll(work, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(work)
	steps := float64(len(heights) + 3)
	var outs []media.Output
	for i, h := range heights {
		base := float64(i) / steps
		o, err := a.tools.Transcode(ctx, src, p, work, h, suffix, lim, func(f float64) { a.setStep(j, fmt.Sprintf("%dp", h), base+f/steps) })
		if err != nil {
			return err
		}
		outs = append(outs, o)
	}
	low := heights[len(heights)-1]
	mp4 := "video" + suffix + ".mp4"
	a.setStep(j, "mp4", float64(len(heights))/steps)
	if err := a.tools.MP4(ctx, src, p, filepath.Join(work, mp4), low, lim, func(f float64) {
		a.setStep(j, "mp4", (float64(len(heights))+f)/steps)
	}); err != nil {
		return err
	}
	a.setStep(j, "thumbnail", (steps-2)/steps)
	custom := a.path("upload", v.ID+".thumb.jpg")
	if _, err := os.Stat(custom); err == nil {
		if err := copyFile(custom, filepath.Join(work, "thumb.jpg")); err != nil {
			return err
		}
	} else if err := a.tools.Thumbnail(ctx, src, p, min(p.Duration*0.2, 3), filepath.Join(work, "thumb.jpg"), lim); err != nil {
		return err
	}
	a.setStep(j, "preview frames", (steps-1)/steps)
	board := "board" + suffix + ".jpg"
	sheet, err := a.tools.Storyboard(ctx, filepath.Join(work, mp4), p, filepath.Join(work, board), lim)
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		a.logf("video %s: no seek preview: %v", v.ID, err) // nice to have, never a reason to fail
		os.Remove(filepath.Join(work, board))
	}
	captions := map[string][]byte{} // rewritten by a trim
	for _, c := range v.Captions {
		raw, err := os.ReadFile(a.captionSrc(v.ID, c.Lang))
		if err != nil {
			return err
		}
		if j.Kind == "trim" {
			cues, err := media.ParseCaptions(raw)
			if err == nil {
				raw = media.WriteVTT(media.CutCues(cues, j.Start, j.End))
			}
			captions[c.Lang] = raw
		}
		if err := os.WriteFile(filepath.Join(work, "cap-"+c.Lang+".vtt"), raw, 0o644); err != nil {
			return err
		}
	}
	if err := writeMaster(work, outs); err != nil {
		return err
	}
	m := catalog.Manifest{Type: "raytube.video", V: 1, Channel: v.Channel, Video: v.ID, Duration: p.Duration,
		Width: p.Width, Height: p.Height, Master: "master.m3u8", MP4: mp4, Thumbnail: "thumb.jpg"}
	if sheet.Count > 0 && fileSize(filepath.Join(work, board)) > 0 {
		m.Storyboard = &catalog.Storyboard{Path: board, Interval: sheet.Interval, Count: sheet.Count, Cols: sheet.Cols, Width: sheet.Width, Height: sheet.Height}
	}
	for _, o := range outs {
		m.Renditions = append(m.Renditions, catalog.Rendition{Height: o.Height, Width: o.Width, Bandwidth: o.Bandwidth, Playlist: o.Playlist})
	}
	sha, size, err := writeManifest(work, &m, v.Captions)
	if err != nil {
		return err
	}
	final := filepath.Join(dir, v.ID)
	a.mu.Lock()
	defer a.mu.Unlock()
	cur := a.st.Videos[v.ID]
	if cur == nil {
		return errors.New("video deleted while processing")
	}
	os.RemoveAll(final)
	if err := os.Rename(work, final); err != nil {
		return err
	}
	cur.Status, cur.Error, cur.Progress, cur.Working = StatusReady, "", 1, ""
	cur.ManifestSHA, cur.Bytes = sha, size
	cur.Duration, cur.Width, cur.Height = p.Duration, p.Width, p.Height
	switch j.Kind {
	case "trim":
		cur.CutStart = 0
		if fromOrig {
			cur.CutStart = cutAt + j.Start
		} else {
			os.Remove(src)
		}
		cur.Chapters = cutChapters(cur.Chapters, j.Start, j.End)
		for lang, raw := range captions {
			_ = writeAtomic(a.captionSrc(v.ID, lang), raw, 0o600)
		}
	default:
		os.Remove(a.origPath(v.ID))
		cur.OrigBytes, cur.CutStart = 0, 0
		if a.st.Settings.KeepOriginals {
			if n := fileSize(src); os.Rename(src, a.origPath(v.ID)) == nil {
				cur.OrigBytes = n
			}
		} else {
			os.Remove(src)
		}
		if j.Kind == "replace" { // chapters past the end of a shorter version would be refused
			cur.Chapters = cutChapters(cur.Chapters, 0, p.Duration)
		}
	}
	// Captions or a thumbnail added while it was processing are folded in here; this also
	// signs the new catalog.
	if err := a.refreshFilesLocked(cur); err != nil {
		a.logf("publish: %v", err)
	}
	a.scheduleLocked()
	a.logf("video %s ready (%d renditions, %s)", v.ID, len(outs), humanBytes(size))
	for _, s := range a.st.Streams {
		if s.ReplayVideo == cur.ID {
			a.liveEvent(s) // live pages that saw the stream end can now link the replay
		}
	}
	return nil
}

func writeMaster(dir string, outs []media.Output) error {
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-INDEPENDENT-SEGMENTS\n")
	for _, o := range outs {
		fmt.Fprintf(&b, "#EXT-X-STREAM-INF:BANDWIDTH=%d,RESOLUTION=%dx%d\n%s\n", o.Bandwidth, o.Width, o.Height, o.Playlist)
	}
	return os.WriteFile(filepath.Join(dir, "master.m3u8"), []byte(b.String()), 0o644)
}

// writeManifest lists every file in dir with its digest and writes manifest.json; it returns
// the manifest's sha256 and the total size.
func writeManifest(dir string, m *catalog.Manifest, caps []Caption) (string, int64, error) {
	m.Files = nil
	m.Captions = nil
	for _, c := range caps {
		m.Captions = append(m.Captions, catalog.Caption{Lang: c.Lang, Label: c.Label, Path: "cap-" + c.Lang + ".vtt"})
	}
	var total int64
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if rel == "manifest.json" {
			return nil
		}
		if !catalog.SafePath(rel) {
			return fmt.Errorf("unexpected output file %q", rel)
		}
		sum, n, err := hashFile(p)
		if err != nil {
			return err
		}
		total += n
		m.Files = append(m.Files, catalog.File{Path: rel, SHA256: sum, Size: n})
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Path < m.Files[j].Path })
	b, err := json.Marshal(m)
	if err != nil {
		return "", 0, err
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o644); err != nil {
		return "", 0, err
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:]), total + int64(len(b)), nil
}

func hashFile(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// VideoPatch changes a video's details; nil fields stay. ClearSchedule publishes now.
type VideoPatch struct {
	Title         *string    `json:"title"`
	Description   *string    `json:"description"`
	Visibility    *string    `json:"visibility"`
	PublishAt     *time.Time `json:"publish_at"`
	ClearSchedule bool       `json:"clear_schedule"`
	Details
}

// UpdateVideo applies p, and re-signs the catalog when what is public changed.
func (a *App) UpdateVideo(id string, p VideoPatch) (*Video, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	stored := a.st.Videos[id]
	if stored == nil {
		return nil, errf("not_found", "no such video")
	}
	cp := *stored // a refused field leaves the video as it was
	v := &cp
	if err := p.Details.apply(v); err != nil {
		return nil, err
	}
	if p.Title != nil {
		if err := checkText(*p.Title, 1, 120, "title"); err != nil {
			return nil, err
		}
		v.Title = strings.TrimSpace(*p.Title)
	}
	if p.Description != nil {
		if err := checkText(*p.Description, 0, 5000, "description"); err != nil {
			return nil, err
		}
		v.Description = *p.Description
	}
	if p.Visibility != nil {
		if !validVisibility(*p.Visibility) {
			return nil, errf("bad_request", "visibility must be public, unlisted or private")
		}
		if v.Visibility == Public && *p.Visibility != Public && v.Published != nil {
			a.tombstoneLocked(v)
		}
		v.Visibility = *p.Visibility
	}
	if p.ClearSchedule {
		v.PublishAt = nil
	} else if p.PublishAt != nil {
		t := p.PublishAt.UTC()
		v.PublishAt = &t
	}
	*stored = cp
	if err := a.republishLocked(v.Channel); err != nil {
		return nil, err
	}
	a.scheduleLocked()
	a.save()
	a.studioEvent("video", stored)
	out := *stored
	return &out, nil
}

// tombstoneLocked records that a once-announced video was withdrawn, so mirrors and indexes
// drop it. Making the video public again announces it anew and takes the withdrawal back.
func (a *App) tombstoneLocked(v *Video) {
	c := a.st.Channels[v.Channel]
	if c == nil {
		return
	}
	for _, w := range c.Withdrawn {
		if w.ID == v.ID {
			return
		}
	}
	c.Withdrawn = append(c.Withdrawn, catalog.Withdrawn{ID: v.ID, At: a.now().UTC()})
	if len(c.Withdrawn) > 5000 {
		c.Withdrawn = c.Withdrawn[len(c.Withdrawn)-5000:]
	}
	v.Published = nil
}

// DeleteVideo withdraws a video and deletes its files and original.
func (a *App) DeleteVideo(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := a.st.Videos[id]
	if v == nil {
		return errf("not_found", "no such video")
	}
	if v.Published != nil {
		a.tombstoneLocked(v)
	}
	delete(a.st.Videos, id)
	a.dropJobsLocked(id)
	os.RemoveAll(a.path("media", v.Channel, id))
	a.comments.drop(id)
	for _, c := range a.st.Channels {
		for _, p := range c.Playlists {
			p.Videos = slices.DeleteFunc(p.Videos, func(x string) bool { return x == id })
		}
	}
	a.removeUploads(id)
	if err := a.republishLocked(v.Channel); err != nil {
		return err
	}
	a.save()
	a.studioEvent("deleted", map[string]string{"id": id})
	return nil
}

// removeUploads deletes everything kept in quarantine for a video.
func (a *App) removeUploads(id string) {
	matches, _ := filepath.Glob(a.path("upload", id+".*"))
	for _, m := range matches {
		os.Remove(m)
	}
}

// RetryVideo queues a failed video again (its original must still be there).
func (a *App) RetryVideo(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := a.st.Videos[id]
	if v == nil || v.Status != StatusFailed {
		return errf("bad_request", "only a failed video can be retried")
	}
	j := &Job{ID: randHex(8), Kind: "transcode", Video: id, State: "queued", Created: a.now().UTC()}
	if _, err := os.Stat(a.srcPath(id)); err != nil {
		if v.Source == "" {
			return errf("bad_request", "the original is gone; upload it again")
		}
		j.Kind, j.URL = "fetch", v.Source
	}
	v.Status, v.Error = StatusQueued, ""
	a.st.Jobs = append(a.st.Jobs, j)
	a.save()
	a.kick()
	return nil
}

func (a *App) captionSrc(id, lang string) string { return a.path("upload", id+".cap-"+lang+".vtt") }

// SetCaption adds or replaces a caption track (SRT or WebVTT, cleaned to plain WebVTT).
func (a *App) SetCaption(id, lang, label string, raw []byte) (*Video, error) {
	if !media.ValidLang(lang) {
		return nil, errf("bad_request", "language must be a tag like en or pt-BR")
	}
	if label == "" {
		label = lang
	}
	if err := checkText(label, 1, 40, "label"); err != nil {
		return nil, err
	}
	cues, err := media.ParseCaptions(raw)
	if err != nil {
		return nil, errf("bad_request", "%v", err)
	}
	if err := writeAtomic(a.captionSrc(id, lang), media.WriteVTT(cues), 0o600); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	v := a.st.Videos[id]
	if v == nil {
		os.Remove(a.captionSrc(id, lang))
		return nil, errf("not_found", "no such video")
	}
	found := false
	for i := range v.Captions {
		if v.Captions[i].Lang == lang {
			v.Captions[i].Label, found = label, true
		}
	}
	if !found {
		if len(v.Captions) >= 20 {
			return nil, errf("bad_request", "at most 20 caption tracks")
		}
		v.Captions = append(v.Captions, Caption{Lang: lang, Label: label})
	}
	err = a.refreshFilesLocked(v)
	out := *v
	return &out, err
}

// RemoveCaption drops a caption track.
func (a *App) RemoveCaption(id, lang string) (*Video, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := a.st.Videos[id]
	if v == nil {
		return nil, errf("not_found", "no such video")
	}
	var keep []Caption
	for _, c := range v.Captions {
		if c.Lang != lang {
			keep = append(keep, c)
		}
	}
	v.Captions = append([]Caption{}, keep...)
	os.Remove(a.captionSrc(id, lang))
	if v.Status == StatusReady {
		os.Remove(a.path("media", v.Channel, id, "cap-"+lang+".vtt"))
	}
	return v, a.refreshFilesLocked(v)
}

// SetThumbnail replaces the thumbnail with an uploaded PNG, JPEG or WebP (re-encoded).
func (a *App) SetThumbnail(id string, r io.Reader) (*Video, error) {
	if a.tools == nil {
		return nil, errf("unavailable", "FFmpeg is not installed")
	}
	tmp := a.path("upload", id+".thumb.in")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(f, io.LimitReader(r, 10<<20+1))
	f.Close()
	defer os.Remove(tmp)
	if err != nil || n > 10<<20 {
		return nil, errf("bad_request", "thumbnail must be under 10 MB")
	}
	lim := media.Limits{Wall: 30 * time.Second, CPU: 30 * time.Second, FileSize: 20 << 20, Threads: 1}
	out := a.path("upload", id+".thumb.jpg")
	if err := a.tools.Image(context.Background(), tmp, out, lim); err != nil {
		return nil, errf("bad_request", "%v", err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	v := a.st.Videos[id]
	if v == nil {
		os.Remove(out)
		return nil, errf("not_found", "no such video")
	}
	v.CustomThumb = true
	return v, a.refreshFilesLocked(v)
}

// refreshFilesLocked copies captions and thumbnail into a ready video's directory, rewrites
// its manifest and re-signs the catalog.
func (a *App) refreshFilesLocked(v *Video) error {
	defer func() { a.save(); a.studioEvent("video", v) }()
	if v.Status != StatusReady {
		return nil
	}
	dir := a.path("media", v.Channel, v.ID)
	for _, c := range v.Captions {
		if err := copyFile(a.captionSrc(v.ID, c.Lang), filepath.Join(dir, "cap-"+c.Lang+".vtt")); err != nil {
			return err
		}
	}
	if v.CustomThumb {
		if err := copyFile(a.path("upload", v.ID+".thumb.jpg"), filepath.Join(dir, "thumb.jpg")); err != nil {
			return err
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return err
	}
	var m catalog.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	sha, size, err := writeManifest(dir, &m, v.Captions)
	if err != nil {
		return err
	}
	v.ManifestSHA, v.Bytes = sha, size
	return a.republishLocked(v.Channel)
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
