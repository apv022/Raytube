package raytube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/apv022/raytube/internal/catalog"
	"github.com/apv022/raytube/internal/media"
)

// Importing the creator's own videos from the web: a direct link to a video file, a PeerTube
// video, or a whole PeerTube channel. Everything arrives private unless the creator says
// otherwise, only public internet addresses are fetched, and the usual size limits apply.

var peerVideoRe = regexp.MustCompile(`^/(?:w|videos/watch|videos/embed)/([A-Za-z0-9-]{10,40})$`)
var peerChannelRe = regexp.MustCompile(`^/(?:c|video-channels)/([A-Za-z0-9_.-]{1,60}(?:@[A-Za-z0-9.-]+)?)(?:/videos)?/?$`)

// importClient follows a few redirects, each checked like the first address.
func (a *App) importClient() *http.Client {
	if a.cfg.HTTPClient != nil {
		return a.cfg.HTTPClient
	}
	return &http.Client{Transport: a.guarded.Transport, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 || r.URL.Scheme != "https" && r.URL.Scheme != "http" {
			return errors.New("too many redirects")
		}
		return nil
	}}
}

func (a *App) importJSON(ctx context.Context, u string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := a.importClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("the site answered %s", resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

// ImportURL queues videos from a web address. It returns the videos it made: one, or all of a
// PeerTube channel (up to 500).
func (a *App) ImportURL(ctx context.Context, nv NewVideo, raw string) ([]Video, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil {
		return nil, errf("bad_request", "give an http:// or https:// address")
	}
	if privateHost(u.String()) && a.cfg.HTTPClient == nil {
		return nil, errf("bad_request", "that address is on a private network; use a file on this computer instead")
	}
	if nv.Title == "" {
		nv.Title = "Imported video" // until the site says what it is called
	}
	if err := a.checkNew(&nv); err != nil {
		return nil, err
	}
	base := u.Scheme + "://" + u.Host
	if m := peerChannelRe.FindStringSubmatch(u.Path); m != nil {
		var ids []string
		for start := 0; len(ids) < 500; start += 100 {
			var page struct {
				Total int `json:"total"`
				Data  []struct {
					UUID string `json:"uuid"`
					Name string `json:"name"`
				} `json:"data"`
			}
			if err := a.importJSON(ctx, fmt.Sprintf("%s/api/v1/video-channels/%s/videos?count=100&start=%d&sort=publishedAt&nsfw=both", base, url.PathEscape(m[1]), start), &page); err != nil {
				return nil, errf("bad_request", "could not read that channel: %v", err)
			}
			for _, d := range page.Data {
				if peerVideoRe.MatchString("/w/" + d.UUID) {
					ids = append(ids, d.UUID)
				}
			}
			if len(page.Data) < 100 {
				break
			}
		}
		if len(ids) == 0 {
			return nil, errf("not_found", "that channel has no public videos")
		}
		out := []Video{}
		for _, id := range ids {
			if a.importedBefore(nv.Channel, base+"/w/"+id) {
				continue
			}
			v, err := a.queueFetch(nv, base+"/w/"+id)
			if err != nil {
				return out, err
			}
			out = append(out, *v)
		}
		return out, nil
	}
	v, err := a.queueFetch(nv, u.String())
	if err != nil {
		return nil, err
	}
	return []Video{*v}, nil
}

// importedBefore keeps a repeated channel import from making second copies.
func (a *App) importedBefore(ch, src string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, v := range a.st.Videos {
		if v.Channel == ch && v.Source == src {
			return true
		}
	}
	return false
}

func (a *App) queueFetch(nv NewVideo, src string) (*Video, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := &Video{ID: catalog.NewVideoID(), Channel: nv.Channel, Title: strings.TrimSpace(nv.Title), Description: nv.Description,
		Visibility: nv.Visibility, Status: StatusQueued, Kind: "vod", Created: a.now().UTC(), Captions: []Caption{}, Source: src}
	if err := nv.Details.apply(v); err != nil {
		return nil, err
	}
	a.st.Videos[v.ID] = v
	a.st.Jobs = append(a.st.Jobs, &Job{ID: randHex(8), Kind: "fetch", Video: v.ID, State: "queued", Created: a.now().UTC(), URL: src})
	a.save()
	a.studioEvent("video", v)
	a.kick()
	out := *v
	return &out, nil
}

// fetchImport downloads a queued import into quarantine, with what the site says about it.
func (a *App) fetchImport(v *Video, j *Job) error {
	if _, err := os.Stat(a.srcPath(v.ID)); err == nil {
		return nil // downloaded before a restart
	}
	a.setStep(j, "downloading", 0)
	u, err := url.Parse(j.URL)
	if err != nil {
		return err
	}
	file := j.URL
	if m := peerVideoRe.FindStringSubmatch(u.Path); m != nil {
		if file, err = a.peerTubeVideo(v, u.Scheme+"://"+u.Host, m[1]); err != nil {
			return fmt.Errorf("could not read that PeerTube video: %w", err)
		}
	} else if v.Title == "Imported video" {
		if n := strings.TrimSuffix(path.Base(u.Path), path.Ext(u.Path)); len(n) > 1 && checkText(n, 1, 120, "title") == nil {
			a.setImported(v.ID, func(v *Video) { v.Title = n })
		}
	}
	a.mu.Lock()
	limit := min(a.st.Settings.MaxUpload, a.roomLocked(v.Channel))
	wall := time.Duration(a.st.Settings.JobTimeoutMin) * time.Minute
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(a.ctx, wall)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", file, nil)
	if err != nil {
		return err
	}
	resp, err := a.importClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("the site answered %s", resp.Status)
	}
	if t := resp.Header.Get("Content-Type"); strings.HasPrefix(t, "text/") {
		return errors.New("that link is a web page, not a video file")
	}
	if resp.ContentLength > limit {
		return fmt.Errorf("the file is %s and there is room for %s", humanBytes(resp.ContentLength), humanBytes(limit))
	}
	part := a.srcPath(v.ID) + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(part)
	var n int64
	last := time.Now()
	buf := make([]byte, 256<<10)
	for {
		k, rerr := resp.Body.Read(buf)
		if n += int64(k); n > limit {
			f.Close()
			return fmt.Errorf("the file is larger than the %s there is room for", humanBytes(limit))
		}
		if _, err := f.Write(buf[:k]); err != nil {
			f.Close()
			return err
		}
		if resp.ContentLength > 0 && time.Since(last) > time.Second {
			last = time.Now()
			a.setStep(j, "downloading", float64(n)/float64(resp.ContentLength))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	a.setImported(v.ID, func(v *Video) { v.SrcBytes = n })
	return os.Rename(part, a.srcPath(v.ID))
}

func (a *App) setImported(id string, f func(*Video)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if v := a.st.Videos[id]; v != nil {
		f(v)
		a.save()
		a.studioEvent("video", v)
	}
}

// peerTubeVideo copies a PeerTube video's title, description, tags, language, chapters and
// captions into v, and returns the address of its best file (up to 1080p).
func (a *App) peerTubeVideo(v *Video, base, id string) (string, error) {
	type file struct {
		URL        string `json:"fileUrl"`
		Resolution struct {
			ID int `json:"id"`
		} `json:"resolution"`
	}
	var d struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Tags        []string `json:"tags"`
		NSFW        bool     `json:"nsfw"`
		Language    struct {
			ID string `json:"id"`
		} `json:"language"`
		Licence struct {
			ID int `json:"id"`
		} `json:"licence"`
		Files     []file `json:"files"`
		Playlists []struct {
			Files []file `json:"files"`
		} `json:"streamingPlaylists"`
	}
	if err := a.importJSON(a.ctx, base+"/api/v1/videos/"+id, &d); err != nil {
		return "", err
	}
	var full struct {
		Description string `json:"description"`
	}
	if a.importJSON(a.ctx, base+"/api/v1/videos/"+id+"/description", &full) == nil && full.Description != "" {
		d.Description = full.Description
	}
	files := d.Files
	for _, p := range d.Playlists {
		files = append(files, p.Files...)
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].Resolution.ID > files[j].Resolution.ID })
	best := ""
	for _, f := range files {
		if strings.HasPrefix(f.URL, "http") && (best == "" || f.Resolution.ID >= 1080) {
			best = f.URL
		}
	}
	if best == "" {
		return "", errors.New("it lists no video file")
	}
	var ch struct {
		Chapters []struct {
			At    float64 `json:"timecode"`
			Title string  `json:"title"`
		} `json:"chapters"`
	}
	_ = a.importJSON(a.ctx, base+"/api/v1/videos/"+id+"/chapters", &ch)
	licences := []string{"", "cc-by", "cc-by-sa", "cc-by-nd", "cc-by-nc", "cc-by-nc-sa", "cc-by-nc-nd", "cc0"}
	a.setImported(v.ID, func(v *Video) {
		clip := func(s string, n int) string { r := []rune(strings.TrimSpace(s)); return string(r[:min(len(r), n)]) }
		if t := clip(d.Name, 120); t != "" && v.Title == "Imported video" {
			v.Title = t
		}
		if v.Description == "" {
			v.Description = clip(d.Description, 5000)
		}
		// Each fact is taken on its own: one the site has in a form RayTube refuses is left out.
		_ = Details{Tags: &d.Tags}.apply(v)
		_ = Details{Language: &d.Language.ID}.apply(v)
		if d.Licence.ID > 0 && d.Licence.ID < len(licences) {
			v.Licence = licences[d.Licence.ID]
		}
		if d.NSFW && v.Sensitive == "" {
			v.Sensitive = "Marked sensitive where it was first published"
		}
		var cs []catalog.Chapter
		for _, c := range ch.Chapters {
			cs = append(cs, catalog.Chapter{At: c.At, Title: clip(c.Title, 100)})
		}
		if len(cs) > 0 {
			_ = Details{Chapters: &cs}.apply(v)
		}
	})
	var caps struct {
		Data []struct {
			Language struct {
				ID    string `json:"id"`
				Label string `json:"label"`
			} `json:"language"`
			Path string `json:"captionPath"`
			URL  string `json:"fileUrl"`
		} `json:"data"`
	}
	if a.importJSON(a.ctx, base+"/api/v1/videos/"+id+"/captions", &caps) == nil {
		for _, c := range caps.Data[:min(len(caps.Data), 20)] {
			src := c.URL
			if src == "" && strings.HasPrefix(c.Path, "/") {
				src = base + c.Path
			}
			if src == "" || !media.ValidLang(c.Language.ID) {
				continue
			}
			req, err := http.NewRequestWithContext(a.ctx, "GET", src, nil)
			if err != nil {
				continue
			}
			resp, err := a.importClient().Do(req)
			if err != nil {
				continue
			}
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, media.MaxCaptionBytes))
			resp.Body.Close()
			if resp.StatusCode == 200 {
				if _, err := a.SetCaption(v.ID, c.Language.ID, c.Language.Label, raw); err != nil {
					a.logf("import %s: captions %s: %v", v.ID, c.Language.ID, err)
				}
			}
		}
	}
	a.mu.Lock()
	if cur := a.st.Videos[v.ID]; cur != nil {
		*v = *cur // the transcode that follows sees the captions
	}
	a.mu.Unlock()
	return best, nil
}
