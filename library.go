package raytube

import (
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/raytube/internal/catalog"
)

// What the public pages read: listings, search, feeds, channels, playlists and videos, all built
// from the verified catalogs this node holds.

// Listing is one video as the public pages list it.
type Listing struct {
	Channel   string    `json:"channel"`
	Handle    string    `json:"handle"`
	Name      string    `json:"channel_name"`
	Avatar    bool      `json:"avatar,omitempty"`
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Duration  float64   `json:"duration"`
	Published time.Time `json:"published"`
	Kind      string    `json:"kind"`
	Captions  []string  `json:"captions,omitempty"`
	Height    int       `json:"height,omitempty"`
	Sensitive string    `json:"sensitive,omitempty"`
	Thumb     string    `json:"thumb,omitempty"` // thumbnail path inside the video's directory
	Here      bool      `json:"here"`            // this node serves the media (own or mirrored)
	Views     *int64    `json:"views,omitempty"` // plays counted by this node, for its own videos
	Endpoint  string    `json:"endpoint,omitempty"`
}

type parsedCatalog struct {
	raw []byte
	c   *catalog.Catalog
}

// knownCatalogs returns every verified catalog this node holds: own, followed, mirrored and
// index-imported. The catalogs are shared: don't change them.
func (a *App) knownCatalogs() map[string]*catalog.Catalog {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make(map[string]*catalog.Catalog, len(a.cats))
	for k, b := range a.cats {
		if len(b) == 0 || a.blockedLocked(k) {
			continue
		}
		p, ok := a.parsed[k]
		if !ok || len(p.raw) != len(b) || &p.raw[0] != &b[0] {
			var c catalog.Catalog
			if json.Unmarshal(b, &c) != nil || c.Channel != k {
				continue
			}
			p = parsedCatalog{b, &c}
			a.parsed[k] = p
		}
		out[k] = p.c
	}
	return out
}

func (a *App) listing(c *catalog.Catalog, e catalog.Entry) Listing {
	l := Listing{Channel: c.Channel, Handle: c.Profile.Handle, Name: c.Profile.Name, Avatar: c.Profile.Avatar != nil, ID: e.ID, Title: e.Title,
		Duration: e.Duration, Published: e.Published, Kind: e.Kind, Captions: e.Captions, Height: e.Height, Sensitive: e.Sensitive, Thumb: e.Thumbnail}
	dir, own := a.mediaDir(c.Channel, e.ID)
	l.Here = dir != ""
	if own {
		a.mu.Lock()
		if v := a.st.Videos[e.ID]; v != nil {
			n := v.Views
			l.Views = &n
		}
		a.mu.Unlock()
	}
	if !l.Here && len(c.Endpoints) > 0 {
		l.Endpoint = c.Endpoints[0]
	}
	return l
}

type found struct {
	c     *catalog.Catalog
	e     catalog.Entry
	score int
}

// page turns matches into listings for one page of results.
func (a *App) page(fs []found, offset, limit int) (out []Listing, more bool) {
	if offset >= len(fs) {
		return []Listing{}, false
	}
	fs = fs[offset:]
	if len(fs) > limit {
		fs, more = fs[:limit], true
	}
	for _, f := range fs {
		out = append(out, a.listing(f.c, f.e))
	}
	return orEmpty(out), more
}

func queryInt(r *http.Request, name string, def, max int) int {
	n, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil || n < 0 {
		return def
	}
	return min(n, max)
}

type chanInfo struct {
	ID          string    `json:"id"`
	Handle      string    `json:"handle"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Avatar      bool      `json:"avatar,omitempty"`
	Videos      int       `json:"videos"`
	Latest      time.Time `json:"latest,omitzero"`
	Hosted      bool      `json:"hosted"`
}

func (a *App) chanInfo(c *catalog.Catalog) chanInfo {
	a.mu.Lock()
	hosted := a.st.Channels[c.Channel] != nil
	a.mu.Unlock()
	i := chanInfo{ID: c.Channel, Handle: c.Profile.Handle, Name: c.Profile.Name, Description: clipRunes(c.Profile.Description, 200),
		Avatar: c.Profile.Avatar != nil, Videos: len(c.Videos), Hosted: hosted}
	if len(c.Videos) > 0 {
		i.Latest = c.Videos[0].Published
	}
	return i
}

func (a *App) liveNow(c *catalog.Catalog) (out []map[string]any) {
	a.mu.Lock()
	hosted := a.st.Channels[c.Channel] != nil
	a.mu.Unlock()
	for _, l := range c.Live {
		m := map[string]any{"channel": c.Channel, "handle": c.Profile.Handle, "channel_name": c.Profile.Name, "avatar": c.Profile.Avatar != nil,
			"id": l.ID, "title": l.Title, "state": l.State, "scheduled": l.Scheduled, "here": hosted}
		if !hosted && len(c.Endpoints) > 0 {
			m["endpoint"] = c.Endpoints[0] // a livestream is served by its own node only
		}
		out = append(out, m)
	}
	return out
}

func (a *App) apiHome(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	name := a.st.Settings.NodeName
	a.mu.Unlock()
	var fs []found
	var live []map[string]any
	var chans []chanInfo
	cats := map[string]int{}
	for _, c := range a.knownCatalogs() {
		if c.Closed {
			continue
		}
		chans = append(chans, a.chanInfo(c))
		for _, e := range c.Videos {
			fs = append(fs, found{c: c, e: e})
			if e.Category != "" {
				cats[e.Category]++
			}
		}
		live = append(live, a.liveNow(c)...)
	}
	newest(fs)
	vids, more := a.page(fs, queryInt(r, "offset", 0, 1e6), queryInt(r, "limit", 48, 100))
	sort.Slice(chans, func(i, j int) bool {
		if chans[i].Hosted != chans[j].Hosted {
			return chans[i].Hosted
		}
		return chans[i].Handle < chans[j].Handle
	})
	sort.SliceStable(live, func(i, j int) bool { return live[i]["state"] == LiveOn && live[j]["state"] != LiveOn })
	writeJSON(w, map[string]any{"node": name, "videos": vids, "more": more, "live": orEmpty(live), "channels": orEmpty(chans[:min(len(chans), 200)]), "categories": cats})
}

func newest(fs []found) {
	sort.Slice(fs, func(i, j int) bool {
		if !fs[i].e.Published.Equal(fs[j].e.Published) {
			return fs[i].e.Published.After(fs[j].e.Published)
		}
		return fs[i].e.ID < fs[j].e.ID
	})
}

// score ranks a match: title first, then tags and channel, then the description. 0 = no match.
func score(c *catalog.Catalog, e catalog.Entry, words []string) int {
	title, tags := strings.ToLower(e.Title), strings.Join(e.Tags, " ")
	who, desc := strings.ToLower(c.Profile.Handle+" "+c.Profile.Name), strings.ToLower(e.Description)
	total := 0
	for _, w := range words {
		n := 0
		if strings.HasPrefix(title, w) || strings.Contains(title, " "+w) {
			n += 10
		} else if strings.Contains(title, w) {
			n += 6
		}
		if strings.Contains(tags, w) {
			n += 5
		}
		if strings.Contains(who, w) {
			n += 4
		}
		if strings.Contains(desc, w) || slices.Contains(e.Captions, w) || slices.ContainsFunc(e.Chapters, func(x catalog.Chapter) bool { return strings.Contains(strings.ToLower(x.Title), w) }) {
			n += 2
		}
		if n == 0 {
			return 0
		}
		total += n
	}
	return total
}

func (a *App) apiSearch(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	q := strings.ToLower(clipRunes(strings.TrimSpace(qs.Get("q")), 100))
	words := strings.Fields(q)
	tag, category, lang, licence := strings.ToLower(qs.Get("tag")), qs.Get("category"), strings.ToLower(qs.Get("language")), qs.Get("licence")
	var after time.Time
	switch qs.Get("date") {
	case "today":
		after = a.now().Add(-24 * time.Hour)
	case "week":
		after = a.now().AddDate(0, 0, -7)
	case "month":
		after = a.now().AddDate(0, -1, 0)
	case "year":
		after = a.now().AddDate(-1, 0, 0)
	}
	match := func(e catalog.Entry) bool {
		if tag != "" && !slices.Contains(e.Tags, tag) || category != "" && e.Category != category || licence != "" && e.Licence != licence ||
			lang != "" && !strings.HasPrefix(strings.ToLower(e.Language), lang) || !after.IsZero() && e.Published.Before(after) {
			return false
		}
		switch qs.Get("length") {
		case "short":
			if e.Duration >= 240 {
				return false
			}
		case "medium":
			if e.Duration < 240 || e.Duration > 1200 {
				return false
			}
		case "long":
			if e.Duration <= 1200 {
				return false
			}
		}
		return (qs.Get("captions") == "" || len(e.Captions) > 0) && (qs.Get("hd") == "" || e.Height >= 720) && (qs.Get("replay") == "" || e.Kind == "replay")
	}
	var fs []found
	var chans []chanInfo
	var lists []playlistInfo
	live := []map[string]any{}
	langs := map[string]int{}
	for _, c := range a.knownCatalogs() {
		if only := qs.Get("channel"); c.Closed || only != "" && c.Channel != only {
			continue
		}
		if len(words) > 0 {
			if matchAll(strings.ToLower(c.Profile.Handle+" "+c.Profile.Name+" "+c.Profile.Description), words) {
				chans = append(chans, a.chanInfo(c))
			}
			for _, p := range c.Playlists {
				if len(p.Videos) > 0 && matchAll(strings.ToLower(p.Title+" "+p.Description), words) {
					lists = append(lists, a.playlistInfo(c, p))
				}
			}
			for _, l := range a.liveNow(c) {
				if matchAll(strings.ToLower(l["title"].(string)+" "+c.Profile.Name), words) {
					live = append(live, l)
				}
			}
		}
		for _, e := range c.Videos {
			if e.Language != "" {
				langs[e.Language]++
			}
			n := 1
			if len(words) > 0 {
				n = score(c, e, words)
			}
			if n > 0 && match(e) {
				fs = append(fs, found{c, e, n})
			}
		}
	}
	newest(fs)
	switch qs.Get("sort") {
	case "new", "":
		if len(words) > 0 && qs.Get("sort") == "" {
			sort.SliceStable(fs, func(i, j int) bool { return fs[i].score > fs[j].score })
		}
	case "old":
		slices.Reverse(fs)
	case "long":
		sort.SliceStable(fs, func(i, j int) bool { return fs[i].e.Duration > fs[j].e.Duration })
	case "plays": // only this node's own counts are known, so others come after
		sort.SliceStable(fs, func(i, j int) bool { return a.plays(fs[i].e.ID) > a.plays(fs[j].e.ID) })
	}
	sort.Slice(chans, func(i, j int) bool { return chans[i].Videos > chans[j].Videos })
	vids, more := a.page(fs, queryInt(r, "offset", 0, 1e6), queryInt(r, "limit", 48, 100))
	writeJSON(w, map[string]any{"q": q, "videos": vids, "more": more, "total": len(fs), "channels": orEmpty(chans[:min(len(chans), 20)]),
		"playlists": orEmpty(lists[:min(len(lists), 20)]), "live": live, "languages": langs})
}

func (a *App) plays(id string) int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	if v := a.st.Videos[id]; v != nil {
		return v.Views
	}
	return -1
}

func matchAll(hay string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

// apiFeed lists the newest videos and livestreams of the channels in c (comma separated). The
// page asks for the ones its viewer follows; the node keeps no record of it.
func (a *App) apiFeed(w http.ResponseWriter, r *http.Request) {
	ids := strings.Split(clipRunes(r.URL.Query().Get("c"), 12000), ",")
	cats := a.knownCatalogs()
	var fs []found
	live, known := []map[string]any{}, []string{}
	for _, id := range ids {
		c := cats[id]
		if c == nil || slices.Contains(known, id) {
			continue
		}
		known = append(known, id)
		live = append(live, a.liveNow(c)...)
		for _, e := range c.Videos {
			fs = append(fs, found{c: c, e: e})
		}
	}
	newest(fs)
	vids, more := a.page(fs, queryInt(r, "offset", 0, 1e6), queryInt(r, "limit", 48, 100))
	writeJSON(w, map[string]any{"videos": vids, "more": more, "live": live, "known": known})
}

type playlistInfo struct {
	ID          string  `json:"id"`
	Channel     string  `json:"channel"`
	Handle      string  `json:"handle"`
	Name        string  `json:"channel_name"`
	Title       string  `json:"title"`
	Description string  `json:"description,omitempty"`
	Count       int     `json:"count"`
	Duration    float64 `json:"duration"`
	First       string  `json:"first,omitempty"` // its first video, for the picture
	Thumb       string  `json:"thumb,omitempty"`
	Here        bool    `json:"here"`
	Endpoint    string  `json:"endpoint,omitempty"`
}

func (a *App) playlistInfo(c *catalog.Catalog, p catalog.Playlist) playlistInfo {
	i := playlistInfo{ID: p.ID, Channel: c.Channel, Handle: c.Profile.Handle, Name: c.Profile.Name, Title: p.Title, Description: p.Description}
	for _, id := range p.Videos {
		if e, ok := c.Video(id); ok {
			if i.Count == 0 {
				l := a.listing(c, e)
				i.First, i.Thumb, i.Here, i.Endpoint = id, l.Thumb, l.Here, l.Endpoint
			}
			i.Count++
			i.Duration += e.Duration
		}
	}
	return i
}

func (a *App) findChannel(ch string) *catalog.Catalog {
	cats := a.knownCatalogs()
	if c := cats[ch]; c != nil {
		return c
	}
	h, ok := strings.CutPrefix(ch, "@") // a handle on this node also works: /c/@name
	if !ok {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, c := range a.st.Channels {
		if c.Handle == h && !c.Closed {
			return cats[id]
		}
	}
	return nil
}

func (a *App) apiChannel(w http.ResponseWriter, r *http.Request) {
	c := a.findChannel(r.PathValue("ch"))
	if c == nil {
		http.NotFound(w, r)
		return
	}
	var fs []found
	for _, e := range c.Videos {
		fs = append(fs, found{c: c, e: e})
	}
	switch r.URL.Query().Get("sort") {
	case "old":
		slices.Reverse(fs)
	case "plays":
		sort.SliceStable(fs, func(i, j int) bool { return a.plays(fs[i].e.ID) > a.plays(fs[j].e.ID) })
	}
	vids, more := a.page(fs, queryInt(r, "offset", 0, 1e6), queryInt(r, "limit", 48, 100))
	var lists []playlistInfo
	for _, p := range c.Playlists {
		if i := a.playlistInfo(c, p); i.Count > 0 {
			lists = append(lists, i)
		}
	}
	writeJSON(w, map[string]any{"channel": c.Channel, "profile": c.Profile, "endpoints": c.Endpoints, "seq": c.Seq, "closed": c.Closed,
		"info": a.chanInfo(c), "videos": vids, "more": more, "total": len(c.Videos), "playlists": orEmpty(lists), "live": orEmpty(a.liveNow(c))})
}

func (a *App) apiPlaylist(w http.ResponseWriter, r *http.Request) {
	c := a.findChannel(r.PathValue("ch"))
	if c != nil {
		for _, p := range c.Playlists {
			if p.ID != r.PathValue("pid") {
				continue
			}
			vids := []Listing{}
			for _, id := range p.Videos {
				if e, ok := c.Video(id); ok {
					vids = append(vids, a.listing(c, e))
				}
			}
			writeJSON(w, map[string]any{"playlist": a.playlistInfo(c, p), "videos": vids, "profile": c.Profile})
			return
		}
	}
	http.NotFound(w, r)
}

// related suggests what to watch next: videos that share tags or a category, then the same
// channel's, newest first. It is the same for everybody.
func (a *App) related(c *catalog.Catalog, cur catalog.Entry, n int) []Listing {
	var fs []found
	for _, k := range a.knownCatalogs() {
		for _, e := range k.Videos {
			if e.ID == cur.ID {
				continue
			}
			s := 0
			for _, t := range e.Tags {
				if slices.Contains(cur.Tags, t) {
					s += 4
				}
			}
			if e.Category != "" && e.Category == cur.Category {
				s += 2
			}
			if k.Channel == c.Channel {
				s += 3
			}
			if e.Sensitive != "" && cur.Sensitive == "" {
				s -= 100
			}
			fs = append(fs, found{k, e, s})
		}
	}
	newest(fs)
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].score > fs[j].score })
	out, _ := a.page(fs, 0, n)
	return out
}

// apiVideo is what the watch page needs: the entry, the channel profile, the manifest and its
// digest, and the other places that serve it (for failover).
func (a *App) apiVideo(w http.ResponseWriter, r *http.Request) {
	ch, vid := r.PathValue("ch"), r.PathValue("vid")
	dir, own := a.mediaDir(ch, vid)
	c := a.knownCatalogs()[ch]
	if c == nil {
		http.NotFound(w, r)
		return
	}
	out := map[string]any{"channel": ch, "id": vid, "here": dir != "", "own": own, "profile": c.Profile, "endpoints": orEmpty(c.Endpoints), "busy": a.busy()}
	e, listed := c.Video(vid)
	if listed {
		out["related"] = a.related(c, e, 20)
	} else {
		// Unlisted: only from this node's own state.
		a.mu.Lock()
		v := a.st.Videos[vid]
		if v == nil || v.Channel != ch || v.Visibility != Unlisted || !a.publiclyServed(v) {
			a.mu.Unlock()
			http.NotFound(w, r)
			return
		}
		e = catalog.Entry{ID: vid, Title: v.Title, Description: v.Description, Published: v.Created, Duration: v.Duration, Kind: v.Kind, Tags: v.Tags,
			Category: v.Category, Language: v.Language, Licence: v.Licence, Sensitive: v.Sensitive, Chapters: v.chapters(), NoDownload: v.NoDownload,
			NoComments: a.commentPolicyLocked(v) == CommentsOff, Manifest: catalog.File{SHA256: v.ManifestSHA}, Bytes: v.Bytes, Height: v.Height}
		a.mu.Unlock()
		out["unlisted"], out["endpoints"], out["related"] = true, []string{}, []Listing{}
	}
	out["title"], out["description"], out["published"], out["duration"], out["kind"] = e.Title, e.Description, e.Published, e.Duration, e.Kind
	out["tags"], out["category"], out["language"], out["licence"], out["sensitive"] = orEmpty(e.Tags), e.Category, e.Language, e.Licence, e.Sensitive
	out["chapters"], out["no_download"], out["no_comments"], out["bytes"] = orEmpty(e.Chapters), e.NoDownload, e.NoComments, e.Bytes
	out["manifest_sha256"] = e.Manifest.SHA256
	if own {
		out["views"] = a.plays(vid)
	}
	if dir != "" {
		if m, _, ok := manifests.get(a.path("mirror", ch, vid, "manifest.json")); ok && !own {
			out["manifest"] = m
		} else if m, _, ok := manifests.get(a.path("media", ch, vid, "manifest.json")); ok {
			out["manifest"] = m
		}
	}
	writeJSON(w, out)
}

// apiNode is what the pages need to know about this node.
func (a *App) apiNode(w http.ResponseWriter, r *http.Request) {
	n := a.nodeInfo()
	a.mu.Lock()
	s := a.st.Settings
	var mirrored, channels int
	for _, x := range a.st.Remotes {
		if x.Mirror {
			mirrored++
		}
		channels++
	}
	a.mu.Unlock()
	writeJSON(w, map[string]any{"node": n, "guest_chat": s.GuestChat, "embeds": !s.NoEmbeds, "categories": Categories, "licences": Licences,
		"report_reasons": ReportReasons, "mirrors": mirrored, "channels_known": channels + len(n.Channels), "onion": isOnion(s.PublicURL)})
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
