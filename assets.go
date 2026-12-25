package raytube

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"strings"
	"sync"

	"github.com/apv022/sol/sdk/js"
	kit "github.com/apv022/ui-kit/ui"
)

// Page assets live under /a/<version>/, where the version is a digest of all of them. Browsers may
// keep them for good, and an update never mixes old and new modules.

var assetVersion = sync.OnceValue(func() string {
	h := sha256.New()
	for _, f := range []fs.FS{kit.FS(), webFS, uiFS} {
		_ = fs.WalkDir(f, ".", func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				b, _ := fs.ReadFile(f, p)
				h.Write([]byte(p))
				h.Write(b)
			}
			return nil
		})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
})

// assets serves the kit and the viewer's files, and with studio set the Studio's own.
func assets(studio bool) http.Handler {
	web, _ := fs.Sub(webFS, "web")
	mux := http.NewServeMux()
	mux.Handle("GET /ui/", http.StripPrefix("/ui/", kit.Handler()))
	mux.Handle("GET /web/", http.StripPrefix("/web/", noListing(http.FileServerFS(web))))
	if studio {
		ui, _ := fs.Sub(uiFS, "ui")
		mux.Handle("GET /studio/", http.StripPrefix("/studio/", noListing(http.FileServerFS(ui))))
		mux.HandleFunc("GET /sol.js", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			b, _ := js.FS.ReadFile("sol.js")
			_, _ = w.Write(b)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cw := &cacheWriter{ResponseWriter: w, value: "no-cache"}
		if r.PathValue("ver") == assetVersion() {
			cw.value = "public, max-age=31536000, immutable"
		}
		http.StripPrefix("/a/"+r.PathValue("ver"), mux).ServeHTTP(cw, r)
	})
}

// cacheWriter sets one cache rule for whatever the handler behind it chose.
type cacheWriter struct {
	http.ResponseWriter
	value string
}

func (c *cacheWriter) WriteHeader(code int) {
	if code < 400 {
		c.Header().Set("Cache-Control", c.value)
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *cacheWriter) Write(b []byte) (int, error) {
	if c.Header().Get("Cache-Control") != c.value {
		c.Header().Set("Cache-Control", c.value)
	}
	return c.ResponseWriter.Write(b)
}

func noListing(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// shell fills an HTML page's asset addresses in.
func shell(b []byte) string { return strings.ReplaceAll(string(b), "{{A}}", "/a/"+assetVersion()) }
