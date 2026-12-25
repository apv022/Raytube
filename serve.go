package raytube

import (
	"embed"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apv022/raytube/internal/catalog"
	"github.com/apv022/sol/sdk/go/sol"
)

// The studio: RayTube's private surface, which Sol serves at http://raytube.localhost:<port>/
// to the owner's own devices only. It holds uploads, moderation, live control and operator
// settings. None of it is reachable from the public listener, which is a separate server.

//go:embed ui
var uiFS embed.FS

// StudioHandler serves the studio UI, its actions and its upload and preview routes, and the
// viewer pages for the owner. The owner's devices may all watch; only this machine and the devices
// in Settings.Editors may open the studio or change anything (see access.go). Actions are checked
// one by one, because agents and moderators may call some of them.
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
	studio := http.NewServeMux()
	// Sol reserves /_sol/ on browser origins. Reuse the manifest validator
	// behind the owner gate, without exposing the daemon callback namespace.
	studio.HandleFunc("POST /api/studio-action/{name}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		r.URL.Path = "/_sol/actions/" + r.PathValue("name")
		act.ServeHTTP(w, r)
	})
	studio.HandleFunc("POST /api/upload", a.studioUpload)
	a.uploadRoutes(studio)
	studio.HandleFunc("POST /api/thumb/{vid}", a.studioThumb)
	studio.HandleFunc("POST /api/caption/{vid}", a.studioCaption)
	studio.HandleFunc("POST /api/art/{ch}/{kind}", a.studioArt)
	studio.HandleFunc("GET /api/backups/{name}", a.studioBackup)
	studio.HandleFunc("POST /api/restore", a.studioRestore)
	studio.HandleFunc("GET /api/export/{ch}", a.studioExport)
	studio.HandleFunc("POST /api/import", a.studioImport)
	studio.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) { a.bus.sse(w, r, "studio", nil) })
	studio.HandleFunc("GET /preview/{vid}/{file...}", a.studioPreview)
	studio.HandleFunc("GET /preview-live/{sid}/{file}", func(w http.ResponseWriter, r *http.Request) { a.live.previewHLS(w, r) })
	studio.HandleFunc("GET /studio", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		b, _ := uiFS.ReadFile("ui/index.html")
		_, _ = io.WriteString(w, shell(b))
	})
	watch := http.NewServeMux() // any device of the owner
	a.libraryRoutes(watch)
	watch.HandleFunc("GET /icon.svg", func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, uiFS, "ui/icon.svg") })
	watch.Handle("/", a.viewerHandler(true))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", viewerCSP+"frame-ancestors 'none'")
		if strings.HasPrefix(r.URL.Path, "/_sol/actions/") {
			h.Set("Cache-Control", "no-store")
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			act.ServeHTTP(w, r)
			return
		}
		c := sol.CallerOf(r)
		if !c.Self || c.IsAgent() {
			http.Error(w, "the RayTube studio is for your own devices", http.StatusForbidden)
			return
		}
		if _, p := studio.Handler(r); p != "" {
			if !a.editor(c) {
				a.noteAsker(c.Device)
				a.studioDenied(w, r)
				return
			}
			studio.ServeHTTP(w, r)
			return
		}
		watch.ServeHTTP(w, r)
	})
}

// studioDenied tells one of the owner's other devices how to get editing allowed.
func (a *App) studioDenied(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/studio" {
		studioError(w, errf("forbidden", "this device may watch but not edit; allow it in Studio, Settings, Devices on the computer that runs RayTube"))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	b, _ := uiFS.ReadFile("ui/denied.html")
	_, _ = io.WriteString(w, shell(b))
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

func (a *App) studioArt(w http.ResponseWriter, r *http.Request) {
	c, err := a.SetChannelArt(r.PathValue("ch"), r.PathValue("kind"), http.MaxBytesReader(w, r.Body, 10<<20+1))
	if err != nil {
		studioError(w, err)
		return
	}
	writeJSON(w, c)
}

func (a *App) studioBackup(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !backupNameRe.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(a.path("backups", name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", time.Time{}, f)
}

// studioRestore takes a backup as the request body. The passphrase is a header, so it is in no URL.
func (a *App) studioRestore(w http.ResponseWriter, r *http.Request) {
	pass, err := url.QueryUnescape(r.Header.Get("X-Passphrase"))
	if err != nil {
		studioError(w, errf("bad_request", "bad passphrase header"))
		return
	}
	out, err := a.Restore(r.Body, pass)
	if err != nil {
		studioError(w, err)
		return
	}
	a.audit("raytube.restore", sol.CallerOf(r), nil)
	writeJSON(w, out)
}

// studioExport sends a channel, key included, as a download. Only the Studio's own page may ask.
func (a *App) studioExport(w http.ResponseWriter, r *http.Request) {
	ch := r.PathValue("ch")
	if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" {
		studioError(w, errf("forbidden", "start the export from the Studio"))
		return
	}
	a.mu.Lock()
	c := a.st.Channels[ch]
	handle := ""
	if c != nil && !c.Closed {
		handle = c.Handle
	}
	a.mu.Unlock()
	if handle == "" {
		http.NotFound(w, r)
		return
	}
	a.audit("raytube.channel.export", sol.CallerOf(r), json.RawMessage(`{"channel":"`+ch+`"}`))
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="raytube-`+handle+`.tar.gz"`)
	w.Header().Set("Cache-Control", "no-store")
	if err := a.ExportChannel(ch, w); err != nil {
		a.logf("export %s: %v", ch, err)
		panic(http.ErrAbortHandler) // a cut download, never one that looks whole
	}
}

// studioImport takes an exported channel as the request body.
func (a *App) studioImport(w http.ResponseWriter, r *http.Request) {
	c, err := a.ImportChannel(r.Body)
	if err != nil {
		studioError(w, err)
		return
	}
	a.audit("raytube.channel.import", sol.CallerOf(r), json.RawMessage(`{"channel":"`+c.ID+`"}`))
	writeJSON(w, c)
}
