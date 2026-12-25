package raytube

import (
	"embed"
	"encoding/json"
	"io/fs"
	"mime"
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
	page := func(w http.ResponseWriter, r *http.Request) { a.servePage(w, r, inSol) }
	mux.HandleFunc("GET /{$}", page)
	if inSol {
		mux.HandleFunc("GET /watch", page)
	}
	for _, p := range []string{"/c/{ch}", "/w/{ch}/{vid}", "/l/{ch}/{sid}", "/p/{ch}/{pid}", "/search", "/following", "/subscriptions",
		"/library", "/library/{list}", "/watch-later", "/playlists", "/about"} {
		mux.HandleFunc("GET "+p, page)
	}
	mux.HandleFunc("GET /e/{ch}/{vid}", a.serveEmbed)
	mux.HandleFunc("GET /oembed", a.serveOEmbed)
	mux.Handle("GET /a/{ver}/", assets(inSol))
	mux.Handle("GET /static/", http.StripPrefix("/static/", cacheFor(noListing(http.FileServerFS(static)), 3600)))
	mux.HandleFunc("GET /favicon.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeFileFS(w, r, static, "favicon.svg")
	})
	mux.HandleFunc("GET /node.json", a.serveNodeInfo)
	mux.HandleFunc("GET /c/{ch}/catalog.json", a.serveCatalog)
	mux.HandleFunc("GET /c/{ch}/events", a.serveCatalogEvents)
	mux.HandleFunc("GET /c/{ch}/feed.xml", a.serveFeed)
	mux.HandleFunc("GET /c/{ch}/art/{file}", a.serveArt)
	mux.HandleFunc("GET /c/{ch}/v/{vid}/{file...}", func(w http.ResponseWriter, r *http.Request) { a.serveMedia(w, r, !inSol) })
	mux.HandleFunc("GET /api/node", a.apiNode)
	mux.HandleFunc("GET /api/home", a.apiHome)
	mux.HandleFunc("GET /api/search", a.apiSearch)
	mux.HandleFunc("GET /api/feed", a.apiFeed)
	mux.HandleFunc("GET /api/channel/{ch}", a.apiChannel)
	mux.HandleFunc("GET /api/playlist/{ch}/{pid}", a.apiPlaylist)
	mux.HandleFunc("GET /api/video/{ch}/{vid}", a.apiVideo)
	mux.HandleFunc("GET /api/live/{ch}/{sid}", a.apiLive)
	mux.HandleFunc("GET /index.json", a.serveIndex)
	mux.HandleFunc("GET /live/{ch}/{sid}/{file...}", func(w http.ResponseWriter, r *http.Request) { a.live.servePublic(w, r) })
	mux.HandleFunc("POST /report", a.publicReport)
	mux.HandleFunc("POST /mirror-offer", a.takeOffer)
	a.chat.routes(mux)
	a.comments.routes(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Content-Security-Policy", viewerCSP+"frame-ancestors 'self'")
		// Only reading, and the few things a visitor may send: chat, comments, a report, a
		// mirror's offer. Nothing else changes state here.
		if r.Method == http.MethodOptions {
			h.Set("Access-Control-Allow-Origin", "*")
			h.Set("Access-Control-Allow-Headers", "Range")
			w.WriteHeader(204)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !(r.Method == http.MethodPost && visitorPost(r.URL.Path)) {
			http.Error(w, "read-only", http.StatusMethodNotAllowed)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

const viewerCSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob: http: https:; " +
	"media-src 'self' blob: http: https:; connect-src 'self' http: https:; worker-src 'self' blob:; base-uri 'none'; form-action 'self'; "

func visitorPost(p string) bool {
	return strings.HasPrefix(p, "/chat/") || strings.HasPrefix(p, "/comments/") || p == "/report" || p == "/mirror-offer"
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

func (a *App) blocked(ch string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.blockedLocked(ch)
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

// serveMedia serves one published file. count is false for the owner watching inside Sol, which is
// neither a play nor public bandwidth.
func (a *App) serveMedia(w http.ResponseWriter, r *http.Request, count bool) {
	ch, vid, file := r.PathValue("ch"), r.PathValue("vid"), r.PathValue("file")
	dir, own := a.mediaDir(ch, vid)
	if dir == "" || (file != "manifest.json" && !catalog.SafePath(file)) {
		http.NotFound(w, r)
		return
	}
	mp4 := false
	if file != "manifest.json" {
		m, files, ok := manifests.get(filepath.Join(dir, "manifest.json"))
		if !ok || files[file].SHA256 == "" {
			http.NotFound(w, r) // only files the manifest lists, never anything else in the directory
			return
		}
		mp4 = file == m.MP4
		if r.URL.Query().Has("download") && mp4 {
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.downloadName(ch, vid)}))
		}
	}
	n, ok := serveFile(w, r, dir, file)
	if ok && count {
		a.countEgress(ch, vid, own, n, r.Method == http.MethodGet && r.UserAgent() != nodeAgent && (file == "master.m3u8" || mp4 && (r.Header.Get("Range") == "" || r.Header.Get("Range") == "bytes=0-")))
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

// nodeAgent marks another node keeping a copy, which is not a play.
const nodeAgent = "RayTube-node"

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

// busy reports whether the last full minute used most of the connection the operator described,
// so players try a mirror first.
func (a *App) busy() bool {
	a.mu.Lock()
	up := a.st.Settings.UplinkMbps
	a.mu.Unlock()
	if up <= 0 {
		return false
	}
	m := a.meter.lastHour(a.now())
	return float64(max(m[58], m[59]))*8/60/1e6 > up*0.8
}

func (a *App) countEgress(ch, vid string, own bool, n int64, view bool) {
	a.meter.add(a.now(), n)
	day := a.now().UTC().Format("2006-01-02")
	a.mu.Lock()
	defer a.mu.Unlock()
	a.st.Egress += n
	if a.st.EgressDaily == nil {
		a.st.EgressDaily = map[string]int64{}
	}
	a.st.EgressDaily[day] += n
	trimDays(a.st.EgressDaily, 60)
	if v := a.st.Videos[vid]; v != nil && own {
		v.Egress += n
		if v.Daily == nil {
			v.Daily = map[string]Day{}
		}
		d := v.Daily[day]
		d.Bytes += n
		if view {
			v.Views++
			d.Plays++
		}
		v.Daily[day] = d
		trimDays(v.Daily, 60)
	} else if r := a.st.Remotes[ch]; r != nil {
		r.Served += n
	}
}

// trimDays keeps the newest n days of a per-day record.
func trimDays[T any](m map[string]T, n int) {
	for len(m) > n {
		old := ""
		for d := range m {
			if old == "" || d < old {
				old = d
			}
		}
		delete(m, old)
	}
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
