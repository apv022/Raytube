package raytube

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"sort"
	"time"

	"github.com/apv022/sol/sdk/go/sol"
)

// Who may use the Studio. Sol says who is calling; RayTube decides what they may do:
//   - the owner on this machine: everything;
//   - the owner on another device: Watch, and the Studio once that device is in Settings.Editors;
//   - the owner's agents: actions only, under Sol's approval rules, never the Studio's own routes;
//   - moderators a channel named: the chat moderation actions;
//   - everyone else: nothing here. They use the public listener.

func (a *App) learnDevice(ctx context.Context) {
	if a.cfg.API != nil {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		me, err := a.cfg.API.WhoAmI(c)
		cancel()
		if err != nil {
			a.logf("Sol did not say which device this is: %v", err)
		} else {
			a.mu.Lock()
			a.localDevice = me.Device.ID
			a.mu.Unlock()
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if e, seed := a.cfg.Editor, a.cfg.Editor+a.cfg.EditorSeed; e != "" && a.st.EditorSeed != seed { // once per install
		a.st.EditorSeed = seed
		if !slices.Contains(a.st.Settings.Editors, e) {
			a.st.Settings.Editors = append(a.st.Settings.Editors, e)
		}
		a.save()
	}
}

// editor reports whether c is the owner on a device that may edit. Agents are not editors.
func (a *App) editor(c sol.Caller) bool {
	if !c.Self || c.IsAgent() {
		return false
	}
	return a.trustedDevice(c.Device)
}

func (a *App) trustedDevice(d string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if d == a.localDevice || d == "" && a.cfg.API == nil {
		return true
	}
	return d != "" && slices.Contains(a.st.Settings.Editors, d)
}

// noteAsker remembers a device of the owner that tried to edit, so the host can offer to allow it.
func (a *App) noteAsker(d string) {
	if d == "" {
		return
	}
	a.mu.Lock()
	_, known := a.askers[d]
	if len(a.askers) < 50 || known {
		a.askers[d] = a.now()
	}
	a.mu.Unlock()
	if !known {
		a.studioEvent("asker", map[string]string{"device": d})
	}
}

// StudioDevice is one of the owner's devices, for the access list.
type StudioDevice struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	This  bool      `json:"this"`
	Edits bool      `json:"edits"`
	Asked time.Time `json:"asked,omitzero"`
}

// StudioDevices lists the owner's devices with what each may do.
func (a *App) StudioDevices(ctx context.Context) []StudioDevice {
	names := maps.Clone(a.cfg.DeviceNames)
	if names == nil {
		names = map[string]string{}
	}
	if a.cfg.API != nil {
		if ds, err := a.cfg.API.Devices(ctx); err == nil {
			for _, d := range ds {
				names[d.ID] = d.Name
			}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	ids := map[string]bool{a.localDevice: true}
	for d := range names {
		ids[d] = true
	}
	for _, d := range a.st.Settings.Editors {
		ids[d] = true
	}
	for d := range a.askers {
		ids[d] = true
	}
	var out []StudioDevice
	for d := range ids {
		if d == "" {
			continue
		}
		n := names[d]
		if n == "" {
			n = "Device " + d[:min(8, len(d))]
			if d == a.localDevice {
				n = "This computer"
			}
		}
		out = append(out, StudioDevice{ID: d, Name: n, This: d == a.localDevice, Edits: d == a.localDevice || slices.Contains(a.st.Settings.Editors, d), Asked: a.askers[d]})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].This != out[j].This {
			return out[i].This
		}
		return out[i].Name < out[j].Name
	})
	return orEmpty(out)
}

// SetEditor lets one of the owner's other devices use the Studio, or stops it.
func (a *App) SetEditor(device string, allow bool) error {
	if device == "" || len(device) > 200 {
		return errf("bad_request", "name a device")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if device == a.localDevice {
		return errf("bad_request", "this computer always has the Studio")
	}
	e := slices.DeleteFunc(slices.Clone(a.st.Settings.Editors), func(d string) bool { return d == device })
	if allow {
		e = append(e, device)
	}
	delete(a.askers, device)
	a.st.Settings.Editors = e
	a.save()
	return nil
}

// Library is the owner's viewing library (subscriptions, playlists, history, positions) as the
// pages keep it, shared by their own devices through Sol. The node only stores it.
type Library struct {
	Rev  uint64          `json:"rev"`
	Data json.RawMessage `json:"data"`
}

const maxLibrary = 4 << 20

func (a *App) libraryRoutes(mux *http.ServeMux) {
	load := func() Library {
		var l Library
		if b, err := readFileLimit(a.path("library.json"), maxLibrary+1024); err == nil {
			_ = json.Unmarshal(b, &l)
		}
		if l.Data == nil {
			l.Data = json.RawMessage("null")
		}
		return l
	}
	mux.HandleFunc("GET /api/library", func(w http.ResponseWriter, r *http.Request) {
		a.libMu.Lock()
		defer a.libMu.Unlock()
		writeJSON(w, load())
	})
	mux.HandleFunc("PUT /api/library", func(w http.ResponseWriter, r *http.Request) {
		var in Library
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLibrary)).Decode(&in); err != nil || len(in.Data) == 0 || in.Data[0] != '{' {
			sol.WriteError(w, errf("bad_request", "send {rev, data}"))
			return
		}
		a.libMu.Lock()
		defer a.libMu.Unlock()
		cur := load()
		if in.Rev != cur.Rev { // another device saved first: the page merges and tries again
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(cur)
			return
		}
		cur.Rev++
		cur.Data = in.Data
		b, _ := json.Marshal(cur)
		if err := writeAtomic(a.path("library.json"), b, 0o600); err != nil {
			sol.WriteError(w, err)
			return
		}
		a.bus.publish("library", event{Type: "library", Data: []byte(itoa(cur.Rev))})
		writeJSON(w, map[string]uint64{"rev": cur.Rev})
	})
}
