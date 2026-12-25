package raytube

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apv022/raytube/internal/catalog"
)

// Resumable uploads (studio only): start one, send the file in pieces, and after a dropped
// connection or a restart ask how much arrived and go on from there. What arrived is the part
// file's own size, so there is no second record that could disagree with it.

// UploadChunk is the piece size the studio sends.
const UploadChunk = 8 << 20

// partialAge is how long an unfinished upload waits for its creator.
const partialAge = 7 * 24 * time.Hour

// Partial is an unfinished upload.
type Partial struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"` // the file's name, only to recognise it by
	Size     int64     `json:"size"`
	Modified int64     `json:"modified"` // the file's own timestamp, to recognise it by
	Replace  string    `json:"replace,omitempty"`
	Meta     NewVideo  `json:"meta"`
	Started  time.Time `json:"started"`
	Offset   int64     `json:"offset"`
}

type partials struct {
	mu   sync.Mutex
	busy map[string]bool
}

func (a *App) partialPath(id string) string { return a.path("upload", id+".partial.json") }
func (a *App) partPath(id string) string    { return a.path("upload", id+".resume") }

func (a *App) loadPartial(id string) (*Partial, error) {
	if !catalog.ValidVideoID(id) {
		return nil, errf("not_found", "no such upload")
	}
	b, err := os.ReadFile(a.partialPath(id))
	if err != nil {
		return nil, errf("not_found", "no such upload")
	}
	var p Partial
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	p.Offset = fileSize(a.partPath(id))
	return &p, nil
}

// StartUpload reserves an upload of size bytes. With replace set, the file becomes the new
// version of that video.
func (a *App) StartUpload(p Partial) (*Partial, error) {
	if p.Size <= 0 {
		return nil, errf("bad_request", "empty upload")
	}
	channel := p.Meta.Channel
	if p.Replace != "" {
		a.mu.Lock()
		v, err := a.editableLocked(p.Replace)
		if err == nil {
			channel = v.Channel
		}
		a.mu.Unlock()
		if err != nil {
			return nil, err
		}
	} else if err := a.checkNew(&p.Meta); err != nil {
		return nil, err
	}
	waiting := int64(0)
	for _, x := range a.Partials() {
		waiting += x.Size
	}
	a.mu.Lock()
	limit := min(a.st.Settings.MaxUpload, a.roomLocked(channel)-waiting)
	a.mu.Unlock()
	if p.Size > limit {
		return nil, errf("quota", "this file is %s and there is room for %s", humanBytes(p.Size), humanBytes(max(0, limit)))
	}
	p.ID, p.Started, p.Offset = catalog.NewVideoID(), a.now().UTC(), 0
	p.Name = string([]rune(filepath.Base(p.Name))[:min(200, len([]rune(filepath.Base(p.Name))))])
	b, _ := json.Marshal(p)
	if err := writeAtomic(a.partialPath(p.ID), b, 0o600); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(a.partPath(p.ID), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &p, f.Close()
}

// errOffset tells the sender where to go on from.
var errOffset = errors.New("offset")

// WriteUpload appends r at offset. It returns the new state, and the video once the last byte is
// in. A wrong offset returns errOffset with the right one in the state.
func (a *App) WriteUpload(id string, offset int64, r io.Reader) (*Partial, *Video, error) {
	a.partials.mu.Lock()
	if a.partials.busy[id] {
		a.partials.mu.Unlock()
		return nil, nil, errf("conflict", "another part of this upload is being written")
	}
	a.partials.busy[id] = true
	a.partials.mu.Unlock()
	defer func() {
		a.partials.mu.Lock()
		delete(a.partials.busy, id)
		a.partials.mu.Unlock()
	}()
	p, err := a.loadPartial(id)
	if err != nil {
		return nil, nil, err
	}
	if p.Offset != offset {
		return p, nil, errOffset
	}
	if offset < p.Size {
		f, err := os.OpenFile(a.partPath(id), os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, nil, err
		}
		n, err := io.Copy(f, io.LimitReader(r, p.Size-offset))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		p.Offset += n
		if err != nil {
			return p, nil, err // what arrived is kept
		}
	}
	if p.Offset < p.Size {
		return p, nil, nil
	}
	var v *Video
	if p.Replace != "" {
		v, err = a.replaceFile(p.Replace, a.partPath(id), p.Size)
	} else if err = os.Rename(a.partPath(id), a.srcPath(id)); err == nil {
		v, err = a.queueVideo(id, p.Meta, p.Size, "vod")
	}
	if err != nil {
		return p, nil, err
	}
	os.Remove(a.partialPath(id))
	return p, v, nil
}

// CancelUpload drops an unfinished upload.
func (a *App) CancelUpload(id string) error {
	if _, err := a.loadPartial(id); err != nil {
		return err
	}
	os.Remove(a.partialPath(id))
	os.Remove(a.partPath(id))
	return nil
}

// Partials lists unfinished uploads, newest first.
func (a *App) Partials() []Partial {
	out := []Partial{}
	ents, _ := filepath.Glob(a.path("upload", "*.partial.json"))
	for _, e := range ents {
		if p, err := a.loadPartial(strings.TrimSuffix(filepath.Base(e), ".partial.json")); err == nil {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started.After(out[j].Started) })
	return out
}

func (a *App) prunePartials() {
	for _, p := range a.Partials() {
		if a.now().Sub(p.Started) > partialAge {
			_ = a.CancelUpload(p.ID)
		}
	}
}

func (a *App) uploadRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/uploads", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, a.Partials()) })
	mux.HandleFunc("POST /api/uploads", func(w http.ResponseWriter, r *http.Request) {
		var p Partial
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&p); err != nil {
			studioError(w, errf("bad_request", "send JSON"))
			return
		}
		out, err := a.StartUpload(p)
		if err != nil {
			studioError(w, err)
			return
		}
		writeJSON(w, map[string]any{"upload": out, "chunk": UploadChunk})
	})
	mux.HandleFunc("GET /api/uploads/{id}", func(w http.ResponseWriter, r *http.Request) {
		p, err := a.loadPartial(r.PathValue("id"))
		if err != nil {
			studioError(w, err)
			return
		}
		writeJSON(w, p)
	})
	mux.HandleFunc("PUT /api/uploads/{id}", func(w http.ResponseWriter, r *http.Request) {
		off, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
		if err != nil || off < 0 {
			studioError(w, errf("bad_request", "offset is missing"))
			return
		}
		p, v, err := a.WriteUpload(r.PathValue("id"), off, r.Body)
		if errors.Is(err, errOffset) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "offset", "offset": p.Offset})
			return
		}
		if err != nil {
			studioError(w, err)
			return
		}
		writeJSON(w, map[string]any{"offset": p.Offset, "video": v})
	})
	mux.HandleFunc("DELETE /api/uploads/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := a.CancelUpload(r.PathValue("id")); err != nil {
			studioError(w, err)
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	})
}
