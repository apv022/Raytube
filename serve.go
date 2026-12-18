package raytube

import (
	"embed"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/apv022/raytube/internal/catalog"
	"github.com/apv022/sol/sdk/go/sol"
	"github.com/apv022/sol/sdk/js"
	"github.com/apv022/sol/ui/kit"
)

// The studio: RayTube's private surface, which Sol serves at http://raytube.localhost:<port>/
// to the owner's own devices only. It holds uploads, moderation, live control and operator
// settings. None of it is reachable from the public listener, which is a separate server.

//go:embed ui
var uiFS embed.FS

// StudioHandler serves the studio UI, its actions and its upload and preview routes. Every
// request must come from the owner's own devices (Sol-Self), except actions, which the action
// wrapper checks per action (moderators may call the chat moderation actions from their Sol).
func (a *App) StudioHandler() http.Handler {
	m, err := sol.ParseManifest(ManifestJSON)
	if err != nil {
		panic("raytube: app.json: " + err.Error())
	}
	act := sol.NewActions(m)
	a.registerActions(act)
	if miss := act.Missing(); len(miss) > 0 {
		panic("raytube: actions without a handler: " + strings.Join(miss, ", "))
	}
	self := http.NewServeMux()
	self.Handle("GET /kit/", http.StripPrefix("/kit/", http.FileServerFS(kit.FS)))
	self.HandleFunc("GET /sol.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		b, _ := js.FS.ReadFile("sol.js")
		_, _ = w.Write(b)
	})
	self.HandleFunc("GET /hls.light.min.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		b, _ := webFS.ReadFile("web/hls.light.min.js")
		_, _ = w.Write(b)
	})
	// Sol reserves /_sol/ on browser origins. Reuse the manifest validator
	// behind the owner gate, without exposing the daemon callback namespace.
	self.HandleFunc("POST /api/studio-action/{name}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		r.URL.Path = "/_sol/actions/" + r.PathValue("name")
		act.ServeHTTP(w, r)
	})
	self.HandleFunc("POST /api/upload", a.studioUpload)
	self.HandleFunc("POST /api/thumb/{vid}", a.studioThumb)
	self.HandleFunc("POST /api/caption/{vid}", a.studioCaption)
	self.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) { a.bus.sse(w, r, "studio", nil) })
	self.HandleFunc("GET /preview/{vid}/{file...}", a.studioPreview)
	self.HandleFunc("GET /preview-live/{sid}/{file}", func(w http.ResponseWriter, r *http.Request) { a.live.previewHLS(w, r) })
	ui, _ := fs.Sub(uiFS, "ui")
	files := http.FileServerFS(ui)
	for _, name := range []string{"icon.svg", "studio.css", "studio.js"} {
		self.Handle("GET /"+name, files)
	}
	self.HandleFunc("GET /studio", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		b, _ := uiFS.ReadFile("ui/index.html")
		_, _ = w.Write(b)
	})
	self.Handle("/", a.viewerHandler(true))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		if strings.HasPrefix(r.URL.Path, "/_sol/actions/") {
			h.Set("Cache-Control", "no-store")
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			act.ServeHTTP(w, r)
			return
		}
		if !sol.CallerOf(r).Self {
			http.Error(w, "the RayTube studio is for your own devices", http.StatusForbidden)
			return
		}
		self.ServeHTTP(w, r)
	})
}

func studioError(w http.ResponseWriter, err error) {
	sol.WriteError(w, err)
}

// studioUpload streams one upload body into the queue. Metadata travels in the query string
// so the file never has to be buffered or parsed as multipart.
func (a *App) studioUpload(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	nv := NewVideo{Channel: q.Get("channel"), Title: q.Get("title"), Description: q.Get("description"), Visibility: q.Get("visibility")}
	if s := q.Get("publish_at"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			studioError(w, errf("bad_request", "publish_at must be RFC 3339"))
			return
		}
		nv.PublishAt = &t
	}
	v, err := a.Upload(nv, r.Body)
	if err != nil {
		studioError(w, err)
		return
	}
	writeJSON(w, v)
}

func (a *App) studioThumb(w http.ResponseWriter, r *http.Request) {
	v, err := a.SetThumbnail(r.PathValue("vid"), http.MaxBytesReader(w, r.Body, 10<<20))
	if err != nil {
		studioError(w, err)
		return
	}
	writeJSON(w, v)
}

func (a *App) studioCaption(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		studioError(w, errf("too_large", "captions are limited to 2 MB"))
		return
	}
	v, err := a.SetCaption(r.PathValue("vid"), r.URL.Query().Get("lang"), r.URL.Query().Get("label"), raw)
	if err != nil {
		studioError(w, err)
		return
	}
	writeJSON(w, v)
}

// studioPreview plays any of the owner's ready videos, private and unlisted ones included.
func (a *App) studioPreview(w http.ResponseWriter, r *http.Request) {
	vid, file := r.PathValue("vid"), r.PathValue("file")
	a.mu.Lock()
	v := a.st.Videos[vid]
	ok := v != nil && v.Status == StatusReady
	var dir string
	if ok {
		dir = a.path("media", v.Channel, vid)
	}
	a.mu.Unlock()
	if !ok || !catalog.ValidVideoID(vid) || (file != "manifest.json" && !catalog.SafePath(file)) {
		http.NotFound(w, r)
		return
	}
	if file != "manifest.json" {
		if _, files, ok := manifests.get(filepath.Join(dir, "manifest.json")); !ok || files[file].SHA256 == "" {
			http.NotFound(w, r)
			return
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	serveFile(w, r, dir, file)
}
