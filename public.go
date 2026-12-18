package raytube

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apv022/raytube/internal/catalog"
)

//go:embed web
var webFS embed.FS

// ServePublic opens the public listener on addr (a loopback address; Sol's onion publisher
// or an operator's HTTPS adapter puts it in front of viewers). It returns the bound address.
func (a *App) ServePublic(addr string) (string, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "", errf("bad_request", "the public listener binds loopback only; put Tor or an HTTPS proxy in front")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err
	}
	srv := &http.Server{Handler: a.PublicHandler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	a.mu.Lock()
	old := a.public
	a.public = srv
	a.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	go func() { _ = srv.Serve(ln) }()
	return ln.Addr().String(), nil
}

// ClosePublic closes the public listener, if open.
func (a *App) ClosePublic() { a.closePublic() }

func (a *App) closePublic() {
	a.mu.Lock()
	srv := a.public
	a.public = nil
	a.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}

// PublicHandler is the public listener's handler: see the package comment for what it serves.
func (a *App) PublicHandler() http.Handler {
	return a.viewerHandler(false)
}

// viewerHandler serves the same published library in Sol without starting a public listener.
func (a *App) viewerHandler(inSol bool) http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFS, "web")
	page := func(w http.ResponseWriter, r *http.Request) {
		b, _ := webFS.ReadFile("web/index.html")
		if inSol {
			page := strings.Replace(string(b), "<body>", "<body data-sol-watch>", 1)
			page = strings.Replace(page, `class="brand" href="/"`, `class="brand" href="/watch"`, 1)
			b = []byte(strings.Replace(page, "</header>", `<a class="btn" href="/studio">Studio</a></header>`, 1))
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(b)
	}
	mux.HandleFunc("GET /{$}", page)
	if inSol {
		mux.HandleFunc("GET /watch", page)
	}
	mux.HandleFunc("GET /c/{ch}", page)
	mux.HandleFunc("GET /w/{ch}/{vid}", page)
	mux.HandleFunc("GET /l/{ch}/{sid}", page)
	mux.HandleFunc("GET /search", page)
	mux.HandleFunc("GET /subscriptions", page)
	mux.HandleFunc("GET /watch-later", page)
	mux.HandleFunc("GET /playlists", page)
	mux.Handle("GET /static/", http.StripPrefix("/static/", cacheFor(http.FileServerFS(static), 3600)))
	mux.HandleFunc("GET /favicon.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFileFS(w, r, static, "favicon.svg")
	})
	mux.HandleFunc("GET /c/{ch}/catalog.json", a.serveCatalog)
	mux.HandleFunc("GET /c/{ch}/events", a.serveCatalogEvents)
	mux.HandleFunc("GET /c/{ch}/v/{vid}/{file...}", a.serveMedia)
	mux.HandleFunc("GET /api/home", a.apiHome)
	mux.HandleFunc("GET /api/search", a.apiSearch)
	mux.HandleFunc("GET /api/channel/{ch}", a.apiChannel)
	mux.HandleFunc("GET /api/video/{ch}/{vid}", a.apiVideo)
	mux.HandleFunc("GET /api/live/{ch}/{sid}", a.apiLive)
	mux.HandleFunc("GET /index.json", a.serveIndex)
	mux.HandleFunc("GET /live/{ch}/{sid}/{file...}", func(w http.ResponseWriter, r *http.Request) { a.live.servePublic(w, r) })
	a.chat.routes(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: http: https:; "+
			"media-src 'self' blob: http: https:; connect-src 'self' http: https:; worker-src 'self' blob:; frame-ancestors 'self'; base-uri 'none'; form-action 'self'")
		// Only reading, and posting to a chat room that is open. Nothing else changes state here.
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !(r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/chat/")) {
			if r.Method == http.MethodOptions {
				h.Set("Access-Control-Allow-Origin", "*")
				h.Set("Access-Control-Allow-Headers", "Range")
				w.WriteHeader(204)
				return
			}
			http.Error(w, "read-only", http.StatusMethodNotAllowed)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func cacheFor(h http.Handler, sec int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age="+itoa(uint64(sec)))
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	_ = json.NewEncoder(w).Encode(v)
}

// catalogBytes is the signed catalog this node serves for ch: its own, or a followed or
// mirrored channel's latest verified copy.
func (a *App) catalogBytes(ch string) []byte {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.st.Channels[ch] != nil {
		return a.cats[ch]
	}
	if r := a.st.Remotes[ch]; r != nil && (r.Follow || r.Mirror) {
		return a.cats[ch]
	}
	return nil
}

func (a *App) serveCatalog(w http.ResponseWriter, r *http.Request) {
	b := a.catalogBytes(r.PathValue("ch"))
	if b == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(b)
}

func (a *App) serveCatalogEvents(w http.ResponseWriter, r *http.Request) {
	ch := r.PathValue("ch")
	if a.catalogBytes(ch) == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	a.bus.sse(w, r, "catalog:"+ch, func(string) []event {
		if b := a.catalogBytes(ch); b != nil {
			return []event{{Type: "catalog", Data: b}}
		}
		return nil
	})
}

// manifestCache holds parsed manifests by file path, refreshed when the file changes.
type manifestCache struct {
	mu sync.Mutex
	m  map[string]cachedManifest
}

type cachedManifest struct {
	mod   time.Time
	files map[string]catalog.File
	man   *catalog.Manifest
}

var manifests = &manifestCache{m: map[string]cachedManifest{}}

func (c *manifestCache) get(p string) (*catalog.Manifest, map[string]catalog.File, bool) {
	fi, err := os.Stat(p)
	if err != nil {
		return nil, nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[p]; ok && e.mod.Equal(fi.ModTime()) {
		return e.man, e.files, true
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, nil, false
	}
	var m catalog.Manifest
	if json.Unmarshal(b, &m) != nil {
		return nil, nil, false
	}
	e := cachedManifest{mod: fi.ModTime(), files: m.FileMap(), man: &m}
	if len(c.m) > 2000 {
		c.m = map[string]cachedManifest{}
	}
	c.m[p] = e
	return e.man, e.files, true
}

// mediaDir is where this node may serve video vid of channel ch from: its own published (or
// unlisted) copy, or a verified mirror copy the channel's current catalog still lists.
func (a *App) mediaDir(ch, vid string) (dir string, own bool) {
	if !catalog.ValidChannelID(ch) || !catalog.ValidVideoID(vid) {
		return "", false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if v := a.st.Videos[vid]; v != nil && v.Channel == ch {
		if a.publiclyServed(v) {
			return a.path("media", ch, vid), true
		}
		return "", false
	}
	if r := a.st.Remotes[ch]; r != nil && r.Mirror {
		d := a.path("mirror", ch, vid)
		if _, err := os.Stat(filepath.Join(d, ".verified")); err == nil {
			return d, false
		}
	}
	return "", false
}

func (a *App) serveMedia(w http.ResponseWriter, r *http.Request) {
	ch, vid, file := r.PathValue("ch"), r.PathValue("vid"), r.PathValue("file")
	dir, own := a.mediaDir(ch, vid)
	if dir == "" || (file != "manifest.json" && !catalog.SafePath(file)) {
		http.NotFound(w, r)
		return
	}
	if file != "manifest.json" {
		if _, files, ok := manifests.get(filepath.Join(dir, "manifest.json")); !ok || files[file].SHA256 == "" {
			http.NotFound(w, r) // only files the manifest lists, never anything else in the directory
			return
		}
	}
	n, ok := serveFile(w, r, dir, file)
	if ok {
		a.countEgress(vid, own, n, file == "master.m3u8" || (file == "video.mp4" && r.Header.Get("Range") == ""))
	}
}

// serveFile serves one already-checked media file with Range support and returns the bytes sent.
func serveFile(w http.ResponseWriter, r *http.Request, dir, file string) (int64, bool) {
	f, err := os.Open(filepath.Join(dir, filepath.FromSlash(file)))
	if err != nil {
		http.NotFound(w, r)
		return 0, false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		http.NotFound(w, r)
		return 0, false
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges")
	switch {
	case strings.HasSuffix(file, ".m3u8"):
		h.Set("Content-Type", "application/vnd.apple.mpegurl")
		h.Set("Cache-Control", "public, max-age=60")
	case strings.HasSuffix(file, ".ts"):
		h.Set("Content-Type", "video/mp2t")
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	case strings.HasSuffix(file, ".mp4"):
		h.Set("Content-Type", "video/mp4")
		h.Set("Cache-Control", "public, max-age=86400")
	case strings.HasSuffix(file, ".vtt"):
		h.Set("Content-Type", "text/vtt; charset=utf-8")
		h.Set("Cache-Control", "public, max-age=300")
	case strings.HasSuffix(file, ".jpg"):
		h.Set("Content-Type", "image/jpeg")
		h.Set("Cache-Control", "public, max-age=300")
	case file == "manifest.json":
		h.Set("Content-Type", "application/json")
		h.Set("Cache-Control", "public, max-age=60")
	}
	cw := &countingWriter{ResponseWriter: w}
	http.ServeContent(cw, r, "", fi.ModTime(), f)
	return cw.n, true
}

type countingWriter struct {
	http.ResponseWriter
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.n += int64(n)
	return n, err
}

func (c *countingWriter) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// egress counts bytes the public listener sent, per minute, for the operator's view.
type egressMeter struct {
	mu      sync.Mutex
	minutes [60]int64
	stamp   [60]int64
}

func (e *egressMeter) add(now time.Time, n int64) {
	m := now.Unix() / 60
	i := m % 60
	e.mu.Lock()
	if e.stamp[i] != m {
		e.stamp[i], e.minutes[i] = m, 0
	}
	e.minutes[i] += n
	e.mu.Unlock()
}

// lastHour returns bytes per minute for the last 60 minutes, oldest first.
func (e *egressMeter) lastHour(now time.Time) []int64 {
	out := make([]int64, 60)
	m := now.Unix() / 60
	e.mu.Lock()
	defer e.mu.Unlock()
	for k := 0; k < 60; k++ {
		mm := m - int64(59-k)
		i := mm % 60
		if e.stamp[i] == mm {
			out[k] = e.minutes[i]
		}
	}
	return out
}

var meter = &egressMeter{}

func (a *App) countEgress(vid string, own bool, n int64, view bool) {
	meter.add(a.now(), n)
	a.mu.Lock()
	a.st.Egress += n
	if v := a.st.Videos[vid]; v != nil && own {
		v.Egress += n
		if view {
			v.Views++
		}
	}
	a.mu.Unlock()
}

// Listing is one video as the public pages list it.
type Listing struct {
	Channel   string    `json:"channel"`
	Handle    string    `json:"handle"`
	Name      string    `json:"channel_name"`
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Duration  float64   `json:"duration"`
	Published time.Time `json:"published"`
	Kind      string    `json:"kind"`
	Captions  []string  `json:"captions,omitempty"`
	Thumb     string    `json:"thumb,omitempty"` // thumbnail path inside the video's directory
	Here      bool      `json:"here"`            // this node serves the media (own or mirrored)
	Live      bool      `json:"live,omitempty"`
	Endpoint  string    `json:"endpoint,omitempty"` // where to watch it when not here
}

// knownCatalogs returns every verified catalog this node holds: own, followed, mirrored and
// index-imported.
func (a *App) knownCatalogs() map[string]*catalog.Catalog {
	a.mu.Lock()
	raw := make(map[string][]byte, len(a.cats))
	for k, v := range a.cats {
		raw[k] = v
	}
	a.mu.Unlock()
	out := map[string]*catalog.Catalog{}
	for k, b := range raw {
		var c catalog.Catalog
		if json.Unmarshal(b, &c) == nil && c.Channel == k {
			out[k] = &c
		}
	}
	return out
}

func (a *App) listing(c *catalog.Catalog, e catalog.Entry) Listing {
	l := Listing{Channel: c.Channel, Handle: c.Profile.Handle, Name: c.Profile.Name, ID: e.ID, Title: e.Title,
		Duration: e.Duration, Published: e.Published, Kind: e.Kind, Captions: e.Captions, Thumb: e.Thumbnail}
	dir, _ := a.mediaDir(c.Channel, e.ID)
	l.Here = dir != ""
	if !l.Here && len(c.Endpoints) > 0 {
		l.Endpoint = c.Endpoints[0]
	}
	return l
}

func (a *App) apiHome(w http.ResponseWriter, r *http.Request) {
	cats := a.knownCatalogs()
	a.mu.Lock()
	name := a.st.Settings.NodeName
	var hosted []string
	for id := range a.st.Channels {
		hosted = append(hosted, id)
	}
	a.mu.Unlock()
	type chanInfo struct {
		ID     string `json:"id"`
		Handle string `json:"handle"`
		Name   string `json:"name"`
		Videos int    `json:"videos"`
		Hosted bool   `json:"hosted"`
	}
	var vids []Listing
	var live []map[string]any
	var chans []chanInfo
	for id, c := range cats {
		isHosted := false
		for _, h := range hosted {
			isHosted = isHosted || h == id
		}
		chans = append(chans, chanInfo{ID: id, Handle: c.Profile.Handle, Name: c.Profile.Name, Videos: len(c.Videos), Hosted: isHosted})
		for _, e := range c.Videos {
			vids = append(vids, a.listing(c, e))
		}
		for _, l := range c.Live {
			live = append(live, map[string]any{"channel": id, "handle": c.Profile.Handle, "id": l.ID, "title": l.Title, "state": l.State, "scheduled": l.Scheduled, "here": isHosted})
		}
	}
	sort.Slice(vids, func(i, j int) bool { return vids[i].Published.After(vids[j].Published) })
	if len(vids) > 60 {
		vids = vids[:60]
	}
	sort.Slice(chans, func(i, j int) bool { return chans[i].Handle < chans[j].Handle })
	writeJSON(w, map[string]any{"node": name, "videos": orEmpty(vids), "live": orEmpty(live), "channels": orEmpty(chans)})
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (a *App) apiSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if len(q) > 100 {
		q = q[:100]
	}
	words := strings.Fields(q)
	var out []Listing
	var chans []map[string]string
	for _, c := range a.knownCatalogs() {
		prof := strings.ToLower(c.Profile.Handle + " " + c.Profile.Name + " " + c.Profile.Description)
		if len(words) > 0 && matchAll(prof, words) {
			chans = append(chans, map[string]string{"id": c.Channel, "handle": c.Profile.Handle, "name": c.Profile.Name})
		}
		for _, e := range c.Videos {
			hay := strings.ToLower(e.Title + " " + e.Description + " " + c.Profile.Handle + " " + strings.Join(e.Captions, " "))
			if len(words) == 0 || matchAll(hay, words) {
				out = append(out, a.listing(c, e))
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Published.After(out[j].Published) })
	if len(out) > 100 {
		out = out[:100]
	}
	writeJSON(w, map[string]any{"q": q, "videos": orEmpty(out), "channels": orEmpty(chans)})
}

func matchAll(hay string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

func (a *App) apiChannel(w http.ResponseWriter, r *http.Request) {
	ch := r.PathValue("ch")
	c := a.knownCatalogs()[ch]
	if c == nil {
		// A handle on this node also works: /c/@name.
		h := strings.TrimPrefix(ch, "@")
		for _, x := range a.knownCatalogs() {
			if x.Profile.Handle == h {
				a.mu.Lock()
				own := a.st.Channels[x.Channel] != nil
				a.mu.Unlock()
				if own {
					c = x
				}
			}
		}
	}
	if c == nil {
		http.NotFound(w, r)
		return
	}
	var vids []Listing
	for _, e := range c.Videos {
		vids = append(vids, a.listing(c, e))
	}
	writeJSON(w, map[string]any{"channel": c.Channel, "profile": c.Profile, "endpoints": c.Endpoints, "seq": c.Seq,
		"videos": orEmpty(vids), "live": orEmpty(c.Live)})
}

// apiVideo is what the watch page needs: the entry, the channel profile, the manifest and the
// other places that serve it (for failover).
func (a *App) apiVideo(w http.ResponseWriter, r *http.Request) {
	ch, vid := r.PathValue("ch"), r.PathValue("vid")
	dir, _ := a.mediaDir(ch, vid)
	c := a.knownCatalogs()[ch]
	out := map[string]any{"channel": ch, "id": vid, "here": dir != ""}
	if c != nil {
		out["profile"] = c.Profile
		out["endpoints"] = orEmpty(c.Endpoints)
		if e, ok := c.Video(vid); ok {
			out["title"], out["description"], out["published"], out["duration"] = e.Title, e.Description, e.Published, e.Duration
		}
	}
	if _, ok := out["title"]; !ok {
		// Unlisted: only from this node's own state.
		a.mu.Lock()
		v := a.st.Videos[vid]
		ok := v != nil && v.Channel == ch && v.Visibility == Unlisted && a.publiclyServed(v)
		if ok {
			out["title"], out["description"], out["published"], out["duration"] = v.Title, v.Description, v.Created, v.Duration
			out["unlisted"] = true
			out["endpoints"] = []string{}
		}
		a.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
	}
	if dir != "" {
		if m, _, ok := manifests.get(filepath.Join(dir, "manifest.json")); ok {
			out["manifest"] = m
		}
	}
	writeJSON(w, out)
}

// IndexEntry is one channel in a node's opt-in index.
type IndexEntry struct {
	Channel   string   `json:"channel"`
	Handle    string   `json:"handle"`
	Name      string   `json:"name"`
	Seq       uint64   `json:"seq"`
	Endpoints []string `json:"endpoints"`
}

// serveIndex lists channels that opted in to index federation (own and verified remote ones),
// when the operator turned the index on. Directory nodes never collect chat.
func (a *App) serveIndex(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	on := a.st.Settings.ServeIndex
	a.mu.Unlock()
	if !on {
		http.NotFound(w, r)
		return
	}
	var out []IndexEntry
	for _, c := range a.knownCatalogs() {
		if c.Index {
			out = append(out, IndexEntry{Channel: c.Channel, Handle: c.Profile.Handle, Name: c.Profile.Name, Seq: c.Seq, Endpoints: orEmpty(c.Endpoints)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Channel < out[j].Channel })
	w.Header().Set("Access-Control-Allow-Origin", "*")
	writeJSON(w, map[string]any{"type": "raytube.index", "v": 1, "channels": orEmpty(out)})
}
