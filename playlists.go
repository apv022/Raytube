package raytube

import (
	"context"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/apv022/raytube/internal/catalog"
	"github.com/apv022/raytube/internal/media"
)

// SavePlaylist makes a playlist of a channel (empty ID) or replaces one.
func (a *App) SavePlaylist(ch string, p Playlist) (*Playlist, error) {
	if err := checkText(p.Title, 1, 120, "the playlist name"); err != nil {
		return nil, err
	}
	if err := checkText(p.Description, 0, 1000, "the description"); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.st.Channels[ch]
	if c == nil || c.Closed {
		return nil, errf("not_found", "no such channel")
	}
	vids := []string{}
	for _, id := range p.Videos {
		v := a.st.Videos[id]
		if v == nil || v.Channel != ch {
			return nil, errf("bad_request", "a playlist holds this channel's own videos")
		}
		if !slices.Contains(vids, id) {
			vids = append(vids, id)
		}
	}
	if len(vids) > catalog.MaxPlaylistVideos {
		return nil, errf("bad_request", "at most %d videos in a playlist", catalog.MaxPlaylistVideos)
	}
	p.Videos, p.Title = vids, strings.TrimSpace(p.Title)
	i := slices.IndexFunc(c.Playlists, func(x *Playlist) bool { return x.ID == p.ID })
	if p.ID == "" {
		if len(c.Playlists) >= catalog.MaxPlaylists {
			return nil, errf("bad_request", "at most %d playlists", catalog.MaxPlaylists)
		}
		p.ID = catalog.NewVideoID()
		c.Playlists = append(c.Playlists, &p)
	} else if i < 0 {
		return nil, errf("not_found", "no such playlist")
	} else {
		c.Playlists[i] = &p
	}
	err := a.republishLocked(ch)
	a.save()
	out := p
	return &out, err
}

// DeletePlaylist removes a playlist; its videos stay.
func (a *App) DeletePlaylist(ch, id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.st.Channels[ch]
	if c == nil {
		return errf("not_found", "no such channel")
	}
	n := len(c.Playlists)
	c.Playlists = slices.DeleteFunc(c.Playlists, func(x *Playlist) bool { return x.ID == id })
	if len(c.Playlists) == n {
		return errf("not_found", "no such playlist")
	}
	defer a.save()
	return a.republishLocked(ch)
}

// SetChannelArt sets (or with r nil removes) a channel's avatar or banner. The picture is
// re-encoded, and its digest goes in the signed catalog.
func (a *App) SetChannelArt(ch, kind string, r io.Reader) (*Channel, error) {
	if kind != "avatar" && kind != "banner" {
		return nil, errf("bad_request", "art is avatar or banner")
	}
	a.mu.Lock()
	ok := a.st.Channels[ch] != nil
	a.mu.Unlock()
	if !ok {
		return nil, errf("not_found", "no such channel")
	}
	var f *catalog.File
	dst := a.path("art", ch, kind+".jpg")
	if r != nil {
		if a.tools == nil {
			return nil, errf("unavailable", "FFmpeg is not installed")
		}
		tmp, err := os.CreateTemp(a.path("upload"), "art-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(tmp.Name())
		n, err := io.Copy(tmp, io.LimitReader(r, 10<<20+1))
		tmp.Close()
		if err != nil || n > 10<<20 {
			return nil, errf("bad_request", "the picture must be under 10 MB")
		}
		lim := media.Limits{Wall: 30 * time.Second, CPU: 30 * time.Second, FileSize: 20 << 20, Threads: 1}
		enc := a.tools.Avatar
		if kind == "banner" {
			enc = a.tools.Banner
		}
		out := tmp.Name() + ".jpg"
		defer os.Remove(out)
		if err := enc(context.Background(), tmp.Name(), out, lim); err != nil {
			return nil, errf("bad_request", "%v", err)
		}
		sum, size, err := hashFile(out)
		if err != nil {
			return nil, err
		}
		f = &catalog.File{Path: kind + ".jpg", SHA256: sum, Size: size}
		b, err := os.ReadFile(out)
		if err != nil {
			return nil, err
		}
		if err := writeAtomic(dst, b, 0o644); err != nil {
			return nil, err
		}
	} else {
		os.Remove(dst)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.st.Channels[ch]
	if c == nil {
		return nil, errf("not_found", "no such channel")
	}
	if kind == "avatar" {
		c.Avatar = f
	} else {
		c.Banner = f
	}
	err := a.republishLocked(ch)
	a.save()
	out := *c
	return &out, err
}

// serveArt serves a channel's avatar or banner: its own, or a verified copy of a followed one.
func (a *App) serveArt(w http.ResponseWriter, r *http.Request) {
	ch, kind := r.PathValue("ch"), strings.TrimSuffix(r.PathValue("file"), ".jpg")
	if !catalog.ValidChannelID(ch) || kind != "avatar" && kind != "banner" || a.catalogBytes(ch) == nil {
		http.NotFound(w, r)
		return
	}
	serveFile(w, r, a.path("art", ch), kind+".jpg")
}

// syncArt keeps verified copies of a followed channel's pictures.
func (a *App) syncArt(ctx context.Context, ch string, c *catalog.Catalog) {
	for kind, f := range map[string]*catalog.File{"avatar": c.Profile.Avatar, "banner": c.Profile.Banner} {
		dst := a.path("art", ch, kind+".jpg")
		if f == nil {
			os.Remove(dst)
			continue
		}
		if manifestSHA(dst) == f.SHA256 {
			continue
		}
		for _, src := range a.sources(ch) {
			if a.fetchFile(ctx, ch, src+"/c/"+ch+"/art/"+kind+".jpg", dst+".new", *f) == nil {
				_ = os.Rename(dst+".new", dst)
				break
			}
			os.Remove(dst + ".new")
		}
	}
}

// DeleteChannel closes a channel for good. Its videos and pictures go; what stays is a last
// signed catalog that says so, which followers and mirrors pick up and clean up after. With
// moved set, the channel lives on another node now: everything goes here and nothing is
// announced.
func (a *App) DeleteChannel(ch, handle string, moved bool) error {
	a.mu.Lock()
	c := a.st.Channels[ch]
	if c == nil || c.Closed {
		a.mu.Unlock()
		return errf("not_found", "no such channel")
	}
	if strings.TrimPrefix(strings.TrimSpace(handle), "@") != c.Handle {
		a.mu.Unlock()
		return errf("bad_request", "type the channel's handle, %s, to confirm", c.Handle)
	}
	var streams []string
	for _, s := range a.st.Streams {
		if s.Channel == ch {
			if s.State == LiveOn || s.State == LiveReconnecting {
				a.mu.Unlock()
				return errf("conflict", "end the channel's livestream first")
			}
			streams = append(streams, s.ID)
		}
	}
	defer a.live.reload()
	defer a.mu.Unlock()
	for _, id := range streams {
		delete(a.st.Streams, id)
		a.chat.drop(id)
	}
	for id, v := range a.st.Videos {
		if v.Channel != ch {
			continue
		}
		if v.Published != nil {
			a.tombstoneLocked(v)
		}
		delete(a.st.Videos, id)
		a.comments.drop(id)
		a.dropJobsLocked(id)
		a.removeUploads(id)
	}
	os.RemoveAll(a.path("media", ch))
	os.RemoveAll(a.path("art", ch))
	c.Playlists, c.Avatar, c.Banner, c.Offers = nil, nil, nil, nil
	if moved {
		delete(a.st.Channels, ch)
		delete(a.keys, ch)
		delete(a.cats, ch)
		os.Remove(a.path("catalogs", ch+".json"))
		os.Remove(a.keyPath(ch))
		a.save()
		return nil
	}
	c.Closed, c.Description, c.Support, c.Links = true, "", "", nil
	err := a.republishLocked(ch)
	a.save()
	return err
}

func (a *App) dropJobsLocked(id string) {
	for _, j := range a.st.Jobs {
		if j.Video == id && j.State == "queued" {
			j.State, j.Error = "failed", "deleted"
		}
	}
}
