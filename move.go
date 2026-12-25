package raytube

import (
	"archive/tar"
	"compress/gzip"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"crypto/ed25519"

	"github.com/apv022/raytube/internal/catalog"
	"github.com/apv022/raytube/internal/media"
)

// Moving one channel to another node. The export is the channel: its key, records and media.

type channelExport struct {
	Type    string   `json:"type"`
	Channel Channel  `json:"channel"`
	Videos  []Video  `json:"videos"`
	Streams []Stream `json:"streams"`
}

type tarWriter struct {
	*tar.Writer
	a *App
}

func (t tarWriter) bytes(name string, b []byte, mode int64) error {
	if err := t.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(b)), ModTime: t.a.now()}); err != nil {
		return err
	}
	_, err := t.Write(b)
	return err
}

// file streams p, which may be larger than memory. A file that is not there is left out.
func (t tarWriter) file(name, p string, mode int64) error {
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if err := t.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: fi.Size(), ModTime: fi.ModTime()}); err != nil {
		return err
	}
	_, err = io.CopyN(t, f, fi.Size())
	return err
}

func (t tarWriter) dir(prefix, root string, mode int64) error {
	return filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil || !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".tmp-") {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		return t.file(prefix+filepath.ToSlash(rel), p, mode)
	})
}

// ExportChannel writes a channel as a gzipped tar: its key (secret: the file is the channel),
// its records, comments and published media. ImportChannel on another node makes it the same
// channel, with the same ID.
func (a *App) ExportChannel(ch string, w io.Writer) error {
	a.mu.Lock()
	c := a.st.Channels[ch]
	if c == nil || c.Closed {
		a.mu.Unlock()
		return errf("not_found", "no such channel")
	}
	ex := channelExport{Type: "raytube.export", Channel: *c}
	for _, v := range a.st.Videos {
		if v.Channel == ch && v.Status == StatusReady {
			vc := *v
			vc.Working, vc.OrigBytes = "", 0
			ex.Videos = append(ex.Videos, vc)
		}
	}
	for _, s := range a.st.Streams {
		if s.Channel == ch {
			sc := *s
			sc.Key, sc.KeyHash = "", "" // stream keys are node-scoped; the new node issues new ones
			ex.Streams = append(ex.Streams, sc)
		}
	}
	a.mu.Unlock()
	gz, _ := gzip.NewWriterLevel(w, gzip.BestSpeed) // media doesn't compress
	tw := tarWriter{tar.NewWriter(gz), a}
	meta, _ := json.MarshalIndent(ex, "", " ")
	if err := tw.bytes("raytube-export.json", meta, 0o600); err != nil {
		return err
	}
	key, err := os.ReadFile(a.keyPath(ch))
	if err != nil {
		return err
	}
	if err := tw.bytes("channel.key", key, 0o600); err != nil {
		return err
	}
	if err := tw.dir("art/", a.path("art", ch), 0o644); err != nil {
		return err
	}
	for _, v := range ex.Videos {
		if err := tw.dir("media/"+v.ID+"/", a.path("media", ch, v.ID), 0o644); err != nil {
			return err
		}
		for _, cp := range v.Captions {
			if err := tw.file("captions/"+v.ID+".cap-"+cp.Lang+".vtt", a.captionSrc(v.ID, cp.Lang), 0o600); err != nil {
				return err
			}
		}
		if err := tw.file("thumbs/"+v.ID+".jpg", a.path("upload", v.ID+".thumb.jpg"), 0o600); err != nil {
			return err
		}
		if err := tw.file("comments/"+v.ID+".jsonl", a.comments.path(v.ID), 0o600); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// unpack extracts a tar of regular files with clean relative paths into dir, up to limit bytes.
func unpack(tr *tar.Reader, dir string, limit int64, ok func(name string) bool) error {
	var total int64
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errf("bad_request", "the file is damaged: %v", err)
		}
		if h.Typeflag == tar.TypeDir {
			continue
		}
		if h.Typeflag != tar.TypeReg || !catalog.SafePath(h.Name) || !ok(h.Name) {
			return errf("bad_request", "unexpected entry %q in the file", clipRunes(h.Name, 80))
		}
		if total += h.Size; total > limit {
			return errf("quota", "it needs more than the %s there is room for", humanBytes(limit))
		}
		dst := filepath.Join(dir, filepath.FromSlash(h.Name))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return errf("bad_request", "%q is in the file twice", clipRunes(h.Name, 80))
		}
		_, err = io.Copy(f, tr)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return errf("bad_request", "the file is damaged: %v", err)
		}
	}
}

// importedVideo checks one video of an export and rebuilds its record from the fields that may
// come from outside. dir holds its files, every one of which must match the manifest.
func importedVideo(v Video, ch, dir string) (*Video, error) {
	if !catalog.ValidVideoID(v.ID) {
		return nil, errors.New("bad video id")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, err
	}
	m, err := catalog.ParseManifest(raw, v.ManifestSHA, ch, v.ID)
	if err != nil {
		return nil, err
	}
	total := int64(len(raw))
	have := m.FileMap()
	for _, f := range m.Files {
		sum, n, err := hashFile(filepath.Join(dir, filepath.FromSlash(f.Path)))
		if err != nil || n != f.Size || sum != f.SHA256 {
			return nil, errors.New(f.Path + " is damaged")
		}
		total += n
	}
	err = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if rel, _ := filepath.Rel(dir, p); rel != "manifest.json" && have[filepath.ToSlash(rel)].Path == "" {
			return os.Remove(p)
		}
		return os.Chmod(p, 0o644)
	})
	if err != nil {
		return nil, err
	}
	n := &Video{ID: v.ID, Channel: ch, Title: v.Title, Description: v.Description, Visibility: v.Visibility, Status: StatusReady, Kind: "vod",
		Progress: 1, Created: v.Created, PublishAt: v.PublishAt, Published: v.Published, Duration: m.Duration, Width: m.Width, Height: m.Height,
		SrcBytes: max(v.SrcBytes, 0), Bytes: total, Captions: []Caption{}, ManifestSHA: v.ManifestSHA, Views: max(v.Views, 0), Egress: max(v.Egress, 0)}
	if v.Kind == "replay" {
		n.Kind = "replay"
	}
	if checkText(n.Title, 1, 120, "title") != nil || checkText(n.Description, 0, 5000, "description") != nil || !validVisibility(n.Visibility) {
		return nil, errors.New("bad details")
	}
	if err := (Details{Tags: &v.Tags, Category: &v.Category, Language: &v.Language, Licence: &v.Licence, Sensitive: &v.Sensitive,
		NoDownload: &v.NoDownload, Comments: &v.Comments, Chapters: &v.Chapters, Pinned: &v.Pinned}).apply(n); err != nil {
		return nil, err
	}
	for _, c := range v.Captions[:min(len(v.Captions), 20)] {
		if media.ValidLang(c.Lang) && checkText(c.Label, 1, 40, "label") == nil {
			n.Captions = append(n.Captions, c)
		}
	}
	return n, nil
}

// ImportChannel restores an exported channel on this node. Its catalog continues from the
// exported seq, so followers accept it as the same channel's next version; set the new
// public URL first so the catalog points viewers and mirrors here. Everything in the file is
// checked before anything on this node changes.
func (a *App) ImportChannel(r io.Reader) (*Channel, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, errf("bad_request", "not a RayTube export")
	}
	tmp, err := os.MkdirTemp(a.path("upload"), "import-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	a.mu.Lock()
	room := a.roomLocked("")
	a.mu.Unlock()
	if err := unpack(tar.NewReader(gz), tmp, room+64<<20, func(n string) bool {
		d, _, sub := strings.Cut(n, "/")
		return !sub && (n == "raytube-export.json" || n == "channel.key") || sub && slices.Contains([]string{"media", "captions", "thumbs", "comments", "art"}, d)
	}); err != nil {
		return nil, err
	}
	var meta channelExport
	raw, err := os.ReadFile(filepath.Join(tmp, "raytube-export.json"))
	if err != nil || json.Unmarshal(raw, &meta) != nil || meta.Type != "raytube.export" {
		return nil, errf("bad_request", "not a RayTube export")
	}
	keyHex, err := os.ReadFile(filepath.Join(tmp, "channel.key"))
	if err != nil {
		return nil, errf("bad_request", "export is missing its key")
	}
	seed, err := hex.DecodeString(strings.TrimSpace(string(keyHex)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errf("bad_request", "the channel key in the export is damaged")
	}
	k := ed25519.NewKeyFromSeed(seed)
	in := meta.Channel
	ch := in.ID
	if !catalog.ValidChannelID(ch) || catalog.ChannelID(k.Public().(ed25519.PublicKey)) != ch {
		return nil, errf("bad_request", "the key does not match the channel id")
	}
	c := &Channel{ID: ch, Handle: in.Handle, Name: in.Name, Description: in.Description, Created: in.Created, Seq: in.Seq, Endpoints: []string{},
		Withdrawn: []catalog.Withdrawn{}, Index: in.Index, Moderators: in.Moderators, ChatBans: in.ChatBans}
	if !catalog.ValidHandle(c.Handle) || checkText(c.Name, 1, 80, "name") != nil || checkText(c.Description, 0, 2000, "description") != nil || c.Seq > 1<<53 {
		return nil, errf("bad_request", "the channel's details in the export are damaged")
	}
	if checkText(in.Support, 0, 500, "support") == nil {
		c.Support = in.Support
	}
	for _, l := range in.Links[:min(len(in.Links), 8)] {
		if validEndpoint(l.URL) && checkText(l.Label, 1, 40, "label") == nil {
			c.Links = append(c.Links, l)
		}
	}
	for _, e := range in.Endpoints[:min(len(in.Endpoints), 16)] {
		if validEndpoint(e) {
			c.Endpoints = append(c.Endpoints, e)
		}
	}
	for _, w := range in.Withdrawn[:min(len(in.Withdrawn), 5000)] {
		if catalog.ValidVideoID(w.ID) {
			c.Withdrawn = append(c.Withdrawn, w)
		}
	}
	if validCommentPolicy(in.Comments) {
		c.Comments = in.Comments
	}
	c.BlockedWords, _ = cleanWords(in.BlockedWords)
	for kind, f := range map[string]*catalog.File{"avatar": in.Avatar, "banner": in.Banner} {
		if f == nil {
			continue
		}
		if sum, n, err := hashFile(filepath.Join(tmp, "art", kind+".jpg")); err == nil && n <= catalog.MaxArtBytes && sum == f.SHA256 {
			g := &catalog.File{Path: kind + ".jpg", SHA256: sum, Size: n}
			if kind == "avatar" {
				c.Avatar = g
			} else {
				c.Banner = g
			}
		}
	}
	vids := map[string]*Video{}
	for _, v := range meta.Videos {
		n, err := importedVideo(v, ch, filepath.Join(tmp, "media", filepath.Base(v.ID)))
		if err != nil {
			return nil, errf("bad_request", "video %q in the export: %v", clipRunes(v.Title, 60), err)
		}
		vids[n.ID] = n
	}
	for _, p := range in.Playlists {
		if p == nil || !catalog.ValidVideoID(p.ID) || checkText(p.Title, 1, 120, "name") != nil || len(c.Playlists) >= catalog.MaxPlaylists {
			continue
		}
		p.Videos = slices.DeleteFunc(p.Videos, func(id string) bool { return vids[id] == nil })
		if len(p.Videos) <= catalog.MaxPlaylistVideos {
			c.Playlists = append(c.Playlists, p)
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if old := a.st.Channels[ch]; old != nil && !old.Closed {
		return nil, errf("conflict", "this channel is already here")
	}
	for _, h := range a.st.Channels {
		if h.Handle == c.Handle && !h.Closed {
			return nil, errf("conflict", "handle @%s is taken on this node; rename it on the old node first", h.Handle)
		}
	}
	for id := range vids {
		if o := a.st.Videos[id]; o != nil && o.Channel != ch {
			return nil, errf("conflict", "a video in the export has the ID of another video here")
		}
	}
	// Seq continues past anything this node has seen of the channel (as a follower, say).
	if s, ok := a.tracker.Get(ch); ok && s.Seq > c.Seq {
		c.Seq = s.Seq
	}
	if a.st.Remotes[ch] != nil { // the channel moves in: it stops being a remote one
		a.dropRemoteLocked(ch)
	}
	if _, err := a.storeKey(k); err != nil {
		return nil, err
	}
	for id, v := range vids {
		dst := a.path("media", ch, id)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		os.RemoveAll(dst)
		if err := os.Rename(filepath.Join(tmp, "media", id), dst); err != nil {
			return nil, err
		}
		_ = filepath.WalkDir(dst, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				return os.Chmod(p, 0o755)
			}
			return err
		})
		var caps []Caption
		for _, cp := range v.Captions {
			b, err := os.ReadFile(filepath.Join(tmp, "captions", id+".cap-"+cp.Lang+".vtt"))
			if err != nil {
				b, err = os.ReadFile(filepath.Join(dst, "cap-"+cp.Lang+".vtt"))
			}
			if cues, perr := media.ParseCaptions(b); err == nil && perr == nil && writeAtomic(a.captionSrc(id, cp.Lang), media.WriteVTT(cues), 0o600) == nil {
				caps = append(caps, cp)
			}
		}
		v.Captions = append([]Caption{}, caps...)
		if os.Rename(filepath.Join(tmp, "thumbs", id+".jpg"), a.path("upload", id+".thumb.jpg")) == nil {
			v.CustomThumb = true
		}
		a.comments.adopt(id, filepath.Join(tmp, "comments", id+".jsonl"))
		a.st.Videos[id] = v
	}
	for _, s := range meta.Streams {
		if !catalog.ValidVideoID(s.ID) || a.st.Streams[s.ID] != nil || checkText(s.Title, 1, 120, "title") != nil {
			continue
		}
		a.st.Streams[s.ID] = &Stream{ID: s.ID, Channel: ch, Title: s.Title, Visibility: Unlisted, State: LiveOff, Replay: s.Replay,
			Chat: ChatConfig{Mode: ChatRegistered, SlowSeconds: 2, RetentionDays: 30}, Created: s.Created}
		if s.State == LiveEnded {
			a.st.Streams[s.ID].State, a.st.Streams[s.ID].Started, a.st.Streams[s.ID].Ended = LiveEnded, s.Started, s.Ended
			if vids[s.ReplayVideo] != nil {
				a.st.Streams[s.ID].ReplayVideo = s.ReplayVideo
			}
		}
	}
	os.RemoveAll(a.path("art", ch))
	if c.Avatar != nil || c.Banner != nil {
		if err := os.Rename(filepath.Join(tmp, "art"), a.path("art", ch)); err != nil {
			return nil, err
		}
		_ = os.Chmod(a.path("art", ch), 0o755)
	}
	a.st.Channels[ch] = c
	a.keys[ch] = k
	if err := a.republishLocked(ch); err != nil {
		return nil, err
	}
	a.save()
	out := *c
	return &out, nil
}
