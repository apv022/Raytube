package raytube

import (
	"encoding/json"
	"os"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/apv022/raytube/internal/catalog"
)

// CreateChannel makes a channel with a fresh key. handle is node-scoped (lowercase letters,
// digits and _); name is free text. Nothing is copied from the Sol profile unless the caller
// passes it.
func (a *App) CreateChannel(handle, name, description string) (*Channel, error) {
	handle = strings.ToLower(strings.TrimSpace(handle))
	if !catalog.ValidHandle(handle) {
		return nil, errf("bad_request", "handle must be 2 to 32 lowercase letters, digits or _")
	}
	if err := checkText(name, 1, 80, "name"); err != nil {
		return nil, err
	}
	if err := checkText(description, 0, 2000, "description"); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.st.Channels {
		if c.Handle == handle {
			return nil, errf("conflict", "this node already has a channel @%s", handle)
		}
	}
	k, err := catalog.NewKey()
	if err != nil {
		return nil, err
	}
	id, err := a.storeKey(k)
	if err != nil {
		return nil, err
	}
	c := &Channel{ID: id, Handle: handle, Name: name, Description: description, Created: a.now().UTC(),
		Endpoints: []string{}, Withdrawn: []catalog.Withdrawn{}}
	a.st.Channels[id] = c
	a.keys[id] = k
	if err := a.republishLocked(id); err != nil {
		return nil, err
	}
	a.save()
	a.logf("channel @%s created (%s)", handle, id)
	return c, nil
}

// ChannelPatch changes a channel; nil fields stay.
type ChannelPatch struct {
	Handle      *string   `json:"handle"`
	Name        *string   `json:"name"`
	Description *string   `json:"description"`
	Endpoints   *[]string `json:"endpoints"`
	Index       *bool     `json:"index"`
}

// UpdateChannel applies p and signs a new catalog.
func (a *App) UpdateChannel(id string, p ChannelPatch) (*Channel, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c, ok := a.st.Channels[id]
	if !ok {
		return nil, errf("not_found", "no such channel")
	}
	if p.Handle != nil {
		h := strings.ToLower(strings.TrimSpace(*p.Handle))
		if !catalog.ValidHandle(h) {
			return nil, errf("bad_request", "handle must be 2 to 32 lowercase letters, digits or _")
		}
		for _, o := range a.st.Channels {
			if o.Handle == h && o.ID != id {
				return nil, errf("conflict", "this node already has a channel @%s", h)
			}
		}
		c.Handle = h
	}
	if p.Name != nil {
		if err := checkText(*p.Name, 1, 80, "name"); err != nil {
			return nil, err
		}
		c.Name = *p.Name
	}
	if p.Description != nil {
		if err := checkText(*p.Description, 0, 2000, "description"); err != nil {
			return nil, err
		}
		c.Description = *p.Description
	}
	if p.Endpoints != nil {
		var eps []string
		for _, e := range *p.Endpoints {
			e = strings.TrimRight(strings.TrimSpace(e), "/")
			if e == "" {
				continue
			}
			if !validEndpoint(e) || len(eps) >= 16 {
				return nil, errf("bad_request", "endpoints must be http:// or https:// base URLs (at most 16)")
			}
			eps = append(eps, e)
		}
		c.Endpoints = append([]string{}, eps...)
	}
	if p.Index != nil {
		c.Index = *p.Index
	}
	if err := a.republishLocked(id); err != nil {
		return nil, err
	}
	a.save()
	return c, nil
}

func validEndpoint(e string) bool {
	return (strings.HasPrefix(e, "http://") || strings.HasPrefix(e, "https://")) && len(e) < 300 &&
		!strings.ContainsAny(e, " \"'<>\\")
}

func checkText(s string, min, max int, what string) error {
	n := utf8.RuneCountInString(strings.TrimSpace(s))
	if !utf8.ValidString(s) || n < min || n > max {
		return errf("bad_request", "%s must be %d to %d characters", what, min, max)
	}
	return nil
}

// announced reports whether v belongs in its channel's public catalog now.
func (a *App) announced(v *Video) bool {
	return v.Status == StatusReady && v.Visibility == Public && v.ManifestSHA != "" &&
		(v.PublishAt == nil || !v.PublishAt.After(a.now()))
}

// publiclyServed reports whether the public listener may serve v's files (by link).
func (a *App) publiclyServed(v *Video) bool {
	if v.Visibility == Unlisted {
		return v.Status == StatusReady && v.ManifestSHA != "" && (v.PublishAt == nil || !v.PublishAt.After(a.now()))
	}
	return a.announced(v)
}

// republishLocked signs a new catalog for one of this node's channels.
func (a *App) republishLocked(id string) error {
	c := a.st.Channels[id]
	k := a.keys[id]
	if c == nil || k == nil {
		return errf("not_found", "no such channel")
	}
	now := a.now().UTC()
	cat := &catalog.Catalog{Type: "raytube.catalog", V: catalog.Version, Channel: id, Issued: now,
		Profile:   catalog.Profile{Handle: c.Handle, Name: c.Name, Description: c.Description},
		Index:     c.Index,
		Withdrawn: append([]catalog.Withdrawn{}, c.Withdrawn...)}
	if u := strings.TrimRight(a.st.Settings.PublicURL, "/"); u != "" {
		cat.Endpoints = append(cat.Endpoints, u)
	}
	for _, e := range c.Endpoints {
		if !slices.Contains(cat.Endpoints, e) {
			cat.Endpoints = append(cat.Endpoints, e)
		}
	}
	for _, v := range a.st.Videos {
		if v.Channel != id || !a.announced(v) {
			continue
		}
		if v.Published == nil {
			t := now
			if v.PublishAt != nil {
				t = v.PublishAt.UTC()
			}
			v.Published = &t
		}
		e := catalog.Entry{ID: v.ID, Title: v.Title, Description: v.Description, Published: *v.Published,
			Duration: v.Duration, Kind: v.Kind, Bytes: v.Bytes,
			Manifest:  catalog.File{Path: "manifest.json", SHA256: v.ManifestSHA, Size: fileSize(a.path("media", id, v.ID, "manifest.json"))},
			Thumbnail: "thumb.jpg"}
		for _, cp := range v.Captions {
			e.Captions = append(e.Captions, cp.Lang)
		}
		cat.Videos = append(cat.Videos, e)
	}
	sort.Slice(cat.Videos, func(i, j int) bool {
		if !cat.Videos[i].Published.Equal(cat.Videos[j].Published) {
			return cat.Videos[i].Published.After(cat.Videos[j].Published)
		}
		return cat.Videos[i].ID < cat.Videos[j].ID
	})
	for _, s := range a.st.Streams {
		if s.Channel == id && s.Visibility == Public && (s.State == LiveScheduled || s.State == LiveOn) {
			l := catalog.Live{ID: s.ID, Title: s.Title, State: s.State}
			if s.Scheduled != nil {
				t := s.Scheduled.UTC()
				l.Scheduled = &t
			}
			cat.Live = append(cat.Live, l)
		}
	}
	c.Seq++
	cat.Seq = c.Seq
	if err := cat.Sign(k); err != nil {
		return err
	}
	b, err := json.Marshal(cat)
	if err != nil {
		return err
	}
	if _, err := a.tracker.Accept(cat); err != nil {
		return err
	}
	if err := writeAtomic(a.path("catalogs", id+".json"), b, 0o644); err != nil {
		return err
	}
	a.cats[id] = b
	a.bus.publish("catalog:"+id, event{ID: itoa(cat.Seq), Type: "catalog", Data: b})
	a.bus.publish("studio", event{Type: "catalog", Data: []byte(`"` + id + `"`)})
	return nil
}

// scheduleLocked arms the timer for the next scheduled publication.
func (a *App) scheduleLocked() {
	if a.sched != nil {
		a.sched.Stop()
	}
	var next time.Time
	now := a.now()
	for _, v := range a.st.Videos {
		if v.Status == StatusReady && v.PublishAt != nil && v.PublishAt.After(now) && v.Visibility != Private {
			if next.IsZero() || v.PublishAt.Before(next) {
				next = *v.PublishAt
			}
		}
	}
	if next.IsZero() {
		return
	}
	a.sched = time.AfterFunc(next.Sub(now)+50*time.Millisecond, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		changed := map[string]bool{}
		for _, v := range a.st.Videos {
			if v.Published == nil && a.announced(v) {
				changed[v.Channel] = true
			}
		}
		for id := range changed {
			if err := a.republishLocked(id); err != nil {
				a.logf("scheduled publish: %v", err)
			}
		}
		a.scheduleLocked()
		a.save()
	})
}

func fileSize(p string) int64 {
	fi, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return fi.Size()
}

func itoa(n uint64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
