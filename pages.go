package raytube

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/apv022/raytube/internal/catalog"
)

// The HTML shell of the public pages, with what search engines, chat apps and feed readers need
// filled in on the server, plus the embedded player, oEmbed and RSS.

// publicBase is the address to put in links that leave this page: the configured one, or the one
// the request came in on.
func (a *App) publicBase(r *http.Request) string {
	a.mu.Lock()
	u := a.st.Settings.PublicURL
	a.mu.Unlock()
	if u == "" && r != nil {
		u = "http://" + r.Host
	}
	return u
}

type pageMeta struct {
	title, desc, image, url, player, feed string
	status                                int
}

func (a *App) metaFor(r *http.Request) pageMeta {
	base := a.publicBase(r)
	a.mu.Lock()
	m := pageMeta{title: a.st.Settings.NodeName, desc: a.st.Settings.About, url: base + r.URL.Path, status: 200}
	a.mu.Unlock()
	ch, vid := r.PathValue("ch"), r.PathValue("vid")
	if ch == "" {
		return m
	}
	c := a.findChannel(ch)
	if c == nil {
		m.status = 404
		return m
	}
	m.title, m.desc = c.Profile.Name, c.Profile.Description
	m.feed = "/c/" + c.Channel + "/feed.xml"
	if c.Profile.Avatar != nil {
		m.image = base + "/c/" + c.Channel + "/art/avatar.jpg"
	}
	switch {
	case vid != "":
		e, ok := c.Video(vid)
		if !ok {
			v, _, here := a.commentVideo(c.Channel, vid)
			if !here {
				m.status = 404
				return m
			}
			e = catalog.Entry{ID: vid, Title: v.Title, Description: v.Description, Thumbnail: "thumb.jpg"}
		}
		m.title, m.desc = e.Title, e.Description
		if dir, _ := a.mediaDir(c.Channel, vid); dir != "" && e.Sensitive == "" {
			m.image = base + "/c/" + c.Channel + "/v/" + vid + "/thumb.jpg"
		}
		m.player = base + "/e/" + c.Channel + "/" + vid
	case r.PathValue("sid") != "":
		s, ok := a.publicStream(c.Channel, r.PathValue("sid"))
		if !ok {
			m.status = 404
			return m
		}
		m.title = s.Title
	case r.PathValue("pid") != "":
		m.status = 404
		for _, p := range c.Playlists {
			if p.ID == r.PathValue("pid") {
				m.title, m.desc, m.status = p.Title, p.Description, 200
			}
		}
	}
	return m
}

func (a *App) servePage(w http.ResponseWriter, r *http.Request, inSol bool) {
	b, _ := webFS.ReadFile("web/index.html")
	m := a.metaFor(r)
	var head strings.Builder
	esc := html.EscapeString
	fmt.Fprintf(&head, "<title>%s</title>\n", esc(m.title))
	if m.desc != "" {
		fmt.Fprintf(&head, "<meta name=\"description\" content=\"%s\">\n", esc(clipRunes(strings.Join(strings.Fields(m.desc), " "), 200)))
	}
	if !inSol && m.status == 200 {
		prop := func(k, v string) {
			if v != "" {
				fmt.Fprintf(&head, "<meta property=\"%s\" content=\"%s\">\n", k, esc(v))
			}
		}
		prop("og:title", m.title)
		prop("og:description", clipRunes(strings.Join(strings.Fields(m.desc), " "), 200))
		prop("og:url", m.url)
		prop("og:image", m.image)
		if m.player != "" {
			prop("og:type", "video.other")
			prop("og:video:url", m.player)
			prop("og:video:type", "text/html")
			fmt.Fprintf(&head, "<link rel=\"alternate\" type=\"application/json+oembed\" href=\"%s\">\n", esc("/oembed?url="+url.QueryEscape(m.url)))
		}
	}
	if m.feed != "" {
		fmt.Fprintf(&head, "<link rel=\"alternate\" type=\"application/rss+xml\" title=\"RSS\" href=\"%s\">\n", esc(m.feed))
	}
	page := string(b)
	if inSol {
		page = strings.Replace(page, "<body", "<body data-sol-watch", 1)
		page = strings.ReplaceAll(page, "<!--studio-->", `<a class="studio-link" href="/studio"><svg class="ui-icon" aria-hidden="true"><use href="{{A}}/web/icons.svg#broadcast"/></svg><span>Studio</span></a>`)
	}
	p := strings.Replace(shell([]byte(page)), "<!--head-->", head.String(), 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if inSol { // the owner's own library may know a channel this node doesn't
		m.status = 200
	}
	w.WriteHeader(m.status)
	_, _ = w.Write([]byte(p))
}

// serveEmbed is the player alone, for other sites' pages.
func (a *App) serveEmbed(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	off := a.st.Settings.NoEmbeds
	a.mu.Unlock()
	if !off {
		w.Header().Del("X-Frame-Options")
		w.Header().Set("Content-Security-Policy", viewerCSP+"frame-ancestors *")
	}
	b, _ := webFS.ReadFile("web/embed.html")
	m := a.metaFor(r)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(m.status)
	_, _ = w.Write([]byte(strings.Replace(shell(b), "<!--head-->", "<title>"+html.EscapeString(m.title)+"</title>", 1)))
}

func (a *App) serveOEmbed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if f := r.URL.Query().Get("format"); f != "" && f != "json" {
		http.Error(w, "only json", http.StatusNotImplemented)
		return
	}
	u, err := url.Parse(r.URL.Query().Get("url"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	p := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(p) != 3 || p[0] != "w" {
		http.NotFound(w, r)
		return
	}
	c := a.knownCatalogs()[p[1]]
	if c == nil {
		http.NotFound(w, r)
		return
	}
	e, ok := c.Video(p[2])
	if !ok {
		http.NotFound(w, r)
		return
	}
	a.mu.Lock()
	off, node := a.st.Settings.NoEmbeds, a.st.Settings.NodeName
	a.mu.Unlock()
	base := a.publicBase(r)
	out := map[string]any{"version": "1.0", "type": "link", "title": e.Title, "author_name": c.Profile.Name, "author_url": base + "/c/" + c.Channel,
		"provider_name": node, "provider_url": base, "thumbnail_url": base + "/c/" + c.Channel + "/v/" + e.ID + "/thumb.jpg", "thumbnail_width": 640, "thumbnail_height": 360}
	if !off {
		wd := queryInt(r, "maxwidth", 640, 1920)
		if wd < 200 {
			wd = 640
		}
		ht := wd * 9 / 16
		out["type"], out["width"], out["height"] = "video", wd, ht
		out["html"] = fmt.Sprintf(`<iframe width="%d" height="%d" src="%s" title="%s" allow="fullscreen; picture-in-picture" allowfullscreen></iframe>`,
			wd, ht, html.EscapeString(base+"/e/"+c.Channel+"/"+e.ID), html.EscapeString(e.Title))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

type rssItem struct {
	Title     string        `xml:"title"`
	Link      string        `xml:"link"`
	GUID      rssGUID       `xml:"guid"`
	PubDate   string        `xml:"pubDate"`
	Desc      string        `xml:"description"`
	Enclosure *rssEnclosure `xml:"enclosure,omitempty"`
	Duration  int           `xml:"itunes:duration,omitempty"`
}

type rssGUID struct {
	Perma bool   `xml:"isPermaLink,attr"`
	ID    string `xml:",chardata"`
}

type rssEnclosure struct {
	URL  string `xml:"url,attr"`
	Len  int64  `xml:"length,attr"`
	Type string `xml:"type,attr"`
}

// serveFeed is a channel as RSS, with the MP4 as the enclosure so podcast apps play it too.
func (a *App) serveFeed(w http.ResponseWriter, r *http.Request) {
	c := a.findChannel(r.PathValue("ch"))
	if c == nil {
		http.NotFound(w, r)
		return
	}
	base := a.publicBase(r)
	var feed struct {
		XMLName xml.Name  `xml:"rss"`
		Version string    `xml:"version,attr"`
		Itunes  string    `xml:"xmlns:itunes,attr"`
		Title   string    `xml:"channel>title"`
		Link    string    `xml:"channel>link"`
		Desc    string    `xml:"channel>description"`
		Items   []rssItem `xml:"channel>item"`
	}
	feed.Version, feed.Itunes = "2.0", "http://www.itunes.com/dtds/podcast-1.0.dtd"
	feed.Title, feed.Link, feed.Desc = c.Profile.Name, base+"/c/"+c.Channel, c.Profile.Description
	for _, e := range c.Videos[:min(len(c.Videos), 50)] {
		it := rssItem{Title: e.Title, Link: base + "/w/" + c.Channel + "/" + e.ID, GUID: rssGUID{ID: c.Channel + "/" + e.ID},
			PubDate: e.Published.UTC().Format(time.RFC1123Z), Desc: e.Description, Duration: int(e.Duration)}
		if dir, _ := a.mediaDir(c.Channel, e.ID); dir != "" {
			if m, files, ok := manifests.get(dir + "/manifest.json"); ok && m.MP4 != "" {
				it.Enclosure = &rssEnclosure{URL: base + "/c/" + c.Channel + "/v/" + e.ID + "/" + m.MP4, Len: files[m.MP4].Size, Type: "video/mp4"}
			}
		}
		feed.Items = append(feed.Items, it)
	}
	b, err := xml.Marshal(feed)
	if err != nil {
		http.Error(w, "feed", 500)
		return
	}
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(append([]byte(xml.Header), b...))
}

// downloadName is a file name made from the title.
func (a *App) downloadName(ch, vid string) string {
	name := vid
	if c := a.knownCatalogs()[ch]; c != nil {
		if e, ok := c.Video(vid); ok {
			name = e.Title
		}
	}
	name = strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	return clipRunes(strings.Trim(name, " ."), 100) + ".mp4"
}
