package raytube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apv022/raytube/internal/catalog"
)

// Finding and following other nodes. A node describes itself at /node.json: the public channels
// it hosts and, when its operator allows, the nodes it follows. Nobody runs a list of nodes; each
// one passes on what it knows, and everything in a description is only a hint until the channel's
// signed catalog checks out.

// NodeInfo is a node's description of itself.
type NodeInfo struct {
	Type     string        `json:"type"` // "raytube.node"
	V        int           `json:"v"`
	Name     string        `json:"name"`
	About    string        `json:"about,omitempty"`
	URL      string        `json:"url,omitempty"`
	Channels []NodeChannel `json:"channels"`
	Peers    []NodePeer    `json:"peers,omitempty"`
	Index    bool          `json:"index"`
}

// NodeChannel is one channel in a description.
type NodeChannel struct {
	Channel  string `json:"channel"`
	Handle   string `json:"handle"`
	Name     string `json:"name"`
	Videos   int    `json:"videos"`
	Avatar   bool   `json:"avatar,omitempty"`
	Followed bool   `json:"followed,omitempty"` // filled in for the studio: already here
}

// NodePeer is a node this one follows.
type NodePeer struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

func (a *App) nodeInfo() NodeInfo {
	cats := a.knownCatalogs()
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.st.Settings
	n := NodeInfo{Type: "raytube.node", V: 1, Name: s.NodeName, About: s.About, URL: s.PublicURL, Channels: []NodeChannel{}, Index: s.ServeIndex}
	for id, c := range a.st.Channels {
		if k := cats[id]; k != nil && !c.Closed {
			n.Channels = append(n.Channels, NodeChannel{Channel: id, Handle: c.Handle, Name: c.Name, Videos: len(k.Videos), Avatar: k.Profile.Avatar != nil})
		}
	}
	sort.Slice(n.Channels, func(i, j int) bool { return n.Channels[i].Handle < n.Channels[j].Handle })
	if s.SharePeers {
		for _, p := range a.st.Nodes {
			if !privateHost(p.URL) { // an address inside the operator's network is nobody else's business
				n.Peers = append(n.Peers, NodePeer{Name: p.Name, URL: p.URL})
			}
		}
		sort.Slice(n.Peers, func(i, j int) bool { return n.Peers[i].URL < n.Peers[j].URL })
	}
	return n
}

func (a *App) serveNodeInfo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	writeJSON(w, a.nodeInfo())
}

// cleanNodeURL turns what a person pastes (any page of a node, or a bare host name) into its base.
func cleanNodeURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s != "" && !strings.Contains(s, "://") {
		if strings.Contains(s, ".onion") || privateHost("http://"+s) {
			s = "http://" + s
		} else {
			s = "https://" + s
		}
	}
	b := baseOf(s)
	if !validEndpoint(b) || len(b) < 9 {
		return "", errf("bad_request", "give a node's address, like https://video.example or http://name.onion")
	}
	return b, nil
}

// Discover asks a node what it has. typed says the operator gave the address themselves.
func (a *App) Discover(ctx context.Context, raw string, typed bool) (*NodeInfo, error) {
	base, err := cleanNodeURL(raw)
	if err != nil {
		return nil, err
	}
	var ty []string
	if typed {
		ty = []string{base}
	}
	n := &NodeInfo{}
	b, err := a.get(ctx, ty, base+"/node.json", 4<<20)
	if err == nil {
		err = json.Unmarshal(b, n)
		if err == nil && n.Type != "raytube.node" {
			err = errors.New("not a RayTube node")
		}
	} else if b, herr := a.get(ctx, ty, base+"/api/home", 8<<20); herr == nil {
		// A node from before /node.json lists its channels on its home page.
		var h struct {
			Node     string `json:"node"`
			Channels []struct {
				ID, Handle, Name string
				Videos           int
				Hosted           bool
			} `json:"channels"`
		}
		if err = json.Unmarshal(b, &h); err == nil {
			n.Name = h.Node
			for _, c := range h.Channels {
				if c.Hosted {
					n.Channels = append(n.Channels, NodeChannel{Channel: c.ID, Handle: c.Handle, Name: c.Name, Videos: c.Videos})
				}
			}
		}
	}
	if err != nil {
		return nil, errf("unavailable", "no RayTube node answered at %s (%v)", base, err)
	}
	n.Type, n.URL = "raytube.node", base
	n.Name, n.About = clipRunes(cleanText(n.Name), 80), clipRunes(cleanText(n.About), 1000)
	n.Channels = slices.DeleteFunc(n.Channels, func(c NodeChannel) bool { return !catalog.ValidChannelID(c.Channel) })
	n.Channels = n.Channels[:min(len(n.Channels), 1000)]
	n.Peers = slices.DeleteFunc(n.Peers, func(p NodePeer) bool { return !validEndpoint(p.URL) || privateHost(p.URL) })
	n.Peers = n.Peers[:min(len(n.Peers), 200)]
	a.mu.Lock()
	for i := range n.Channels {
		c := &n.Channels[i]
		c.Handle, c.Name = clipRunes(cleanText(c.Handle), 32), clipRunes(cleanText(c.Name), 80)
		r := a.st.Remotes[c.Channel]
		c.Followed = a.st.Channels[c.Channel] != nil || r != nil && r.Follow
	}
	a.mu.Unlock()
	n.Channels, n.Peers = orEmpty(n.Channels), orEmpty(n.Peers)
	return n, nil
}

// FollowNode follows every public channel a node hosts, and the ones it adds later.
func (a *App) FollowNode(ctx context.Context, raw string, mirror bool) (*PeerNode, error) {
	n, err := a.Discover(ctx, raw, true)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	if n.URL == baseOf(a.st.Settings.PublicURL) {
		a.mu.Unlock()
		return nil, errf("bad_request", "that is this node")
	}
	p := a.st.Nodes[n.URL]
	if p == nil {
		if len(a.st.Nodes) >= 500 {
			a.mu.Unlock()
			return nil, errf("bad_request", "at most 500 nodes")
		}
		p = &PeerNode{URL: n.URL}
		a.st.Nodes[n.URL] = p
	}
	p.Mirror, p.Skip = mirror, nil
	a.mu.Unlock()
	a.applyNode(n)
	a.mu.Lock()
	defer a.mu.Unlock()
	out := *p
	return &out, nil
}

func (a *App) applyNode(n *NodeInfo) {
	a.mu.Lock()
	p := a.st.Nodes[n.URL]
	if p == nil {
		a.mu.Unlock()
		return
	}
	p.Name, p.LastSync, p.LastError = n.Name, a.now().UTC(), ""
	var add []string
	for _, c := range n.Channels {
		r := a.st.Remotes[c.Channel]
		if a.st.Channels[c.Channel] != nil || slices.Contains(p.Skip, c.Channel) || a.blockedLocked(c.Channel) ||
			r != nil && r.Follow && (r.Mirror || !p.Mirror) {
			continue
		}
		add = append(add, c.Channel)
	}
	mirror := p.Mirror
	a.save()
	a.mu.Unlock()
	for _, ch := range add {
		if _, err := a.Follow(n.URL+"/c/"+ch, FollowOptions{Mirror: mirror, node: n.URL}); err != nil {
			a.logf("follow %s: %v", ch, err)
		}
	}
}

// UnfollowNode forgets a node. The channels followed because of it go too, unless keep is set.
func (a *App) UnfollowNode(raw string, keep bool) error {
	base, err := cleanNodeURL(raw)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.st.Nodes[base] == nil {
		return errf("not_found", "not following that node")
	}
	delete(a.st.Nodes, base)
	for ch, r := range a.st.Remotes {
		if r.Node != base {
			continue
		}
		if r.Node = ""; !keep {
			a.dropRemoteLocked(ch)
		}
	}
	a.save()
	return nil
}

// Nodes lists the nodes followed as a whole.
func (a *App) Nodes() []PeerNode {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []PeerNode
	for _, n := range a.st.Nodes {
		out = append(out, *n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].URL < out[j].URL })
	return orEmpty(out)
}

func (a *App) refreshNodes(ctx context.Context) {
	for _, p := range a.Nodes() {
		n, err := a.Discover(ctx, p.URL, true)
		if err != nil {
			a.mu.Lock()
			if x := a.st.Nodes[p.URL]; x != nil {
				x.LastError = err.Error()
			}
			a.mu.Unlock()
			continue
		}
		a.applyNode(n)
	}
}

// Mirror offers. A node that keeps copies may tell the creator's node so. The creator decides
// whether to list it in the signed catalog, which is what players and other mirrors go by.

func (a *App) offerMirror(ctx context.Context, ch string) {
	a.mu.Lock()
	r := a.st.Remotes[ch]
	url := a.st.Settings.PublicURL
	due := r != nil && r.Mirror && r.Offer && r.Copies > 0 && url != "" && a.public != nil && a.now().Sub(a.offered[ch]) > 12*time.Hour
	if due {
		a.offered[ch] = a.now()
	}
	a.mu.Unlock()
	if !due {
		return
	}
	if c := a.knownCatalogs()[ch]; c == nil || slices.Contains(c.Endpoints, url) {
		return
	}
	body, _ := json.Marshal(map[string]string{"channel": ch, "endpoint": url})
	typed := a.typedFor(ch)
	for _, src := range a.sources(ch) {
		cl, err := a.clientFor(src, typed)
		if err != nil {
			continue
		}
		c, cancel := context.WithTimeout(ctx, time.Minute)
		req, _ := http.NewRequestWithContext(c, "POST", src+"/mirror-offer", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := cl.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
		}
		cancel()
		if err == nil && resp.StatusCode == http.StatusNoContent {
			return
		}
	}
}

func (a *App) takeOffer(w http.ResponseWriter, r *http.Request) {
	var in struct{ Channel, Endpoint string }
	if !readJSON(r, &in) || !validEndpoint(in.Endpoint) || strings.ContainsAny(in.Endpoint, "?#@") {
		chatError(w, 400, "bad_request", "send a channel and an endpoint")
		return
	}
	in.Endpoint = strings.TrimRight(in.Endpoint, "/")
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.st.Channels[in.Channel]
	if c == nil || c.Closed {
		chatError(w, 404, "not_found", "that channel isn't hosted here")
		return
	}
	if !slices.Contains(c.Endpoints, in.Endpoint) && !slices.ContainsFunc(c.Offers, func(o MirrorOffer) bool { return o.Endpoint == in.Endpoint }) && len(c.Offers) < 50 {
		c.Offers = append(c.Offers, MirrorOffer{Endpoint: in.Endpoint, At: a.now().UTC()})
		a.save()
		a.studioEvent("offer", map[string]string{"channel": c.ID})
	}
	w.WriteHeader(http.StatusNoContent)
}

// AnswerOffer lists a mirror in the channel's signed catalog, after checking that it really
// serves the channel, or drops the offer.
func (a *App) AnswerOffer(ctx context.Context, ch, endpoint string, accept bool) (*Channel, error) {
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if accept {
		if !validEndpoint(endpoint) {
			return nil, errf("bad_request", "not an address")
		}
		if h := a.checkEndpoint(ctx, ch, endpoint, true); h.Error != "" {
			return nil, errf("unavailable", "that mirror did not serve this channel: %s", h.Error)
		}
	}
	a.mu.Lock()
	c := a.st.Channels[ch]
	if c == nil {
		a.mu.Unlock()
		return nil, errf("not_found", "no such channel")
	}
	c.Offers = slices.DeleteFunc(c.Offers, func(o MirrorOffer) bool { return o.Endpoint == endpoint })
	eps := append([]string{}, c.Endpoints...)
	a.save()
	a.mu.Unlock()
	if accept && !slices.Contains(eps, endpoint) {
		eps = append(eps, endpoint)
	}
	return a.UpdateChannel(ch, ChannelPatch{Endpoints: &eps})
}

// EndpointHealth says whether one address serves a channel now.
type EndpointHealth struct {
	Endpoint string `json:"endpoint"`
	Self     bool   `json:"self,omitempty"`
	OK       bool   `json:"ok"`
	Seq      uint64 `json:"seq"`
	Behind   uint64 `json:"behind"` // catalog versions behind the newest
	Videos   int    `json:"videos"` // of the newest ones checked, how many it can play
	Checked  int    `json:"checked"`
	Millis   int64  `json:"ms"`
	Error    string `json:"error,omitempty"`
}

// Availability checks every address a channel's catalog names: does it answer, is it current,
// and does it have the media.
func (a *App) Availability(ctx context.Context, ch string) ([]EndpointHealth, error) {
	c := a.knownCatalogs()[ch]
	if c == nil {
		return nil, errf("not_found", "no such channel")
	}
	a.mu.Lock()
	own := a.st.Channels[ch] != nil
	a.mu.Unlock()
	out := make([]EndpointHealth, len(c.Endpoints))
	var wg sync.WaitGroup
	for i, e := range c.Endpoints {
		wg.Add(1)
		go func() { defer wg.Done(); out[i] = a.checkEndpoint(ctx, ch, e, own) }()
	}
	wg.Wait()
	return out, nil
}

func (a *App) checkEndpoint(ctx context.Context, ch, ep string, typed bool) EndpointHealth {
	h := EndpointHealth{Endpoint: ep}
	a.mu.Lock()
	h.Self = ep == a.st.Settings.PublicURL
	a.mu.Unlock()
	cur := a.knownCatalogs()[ch]
	if cur == nil {
		h.Error = "unknown channel"
		return h
	}
	ty := a.typedFor(ch)
	if typed {
		ty = append(ty, ep)
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	start := time.Now()
	raw, err := a.get(ctx, ty, ep+"/c/"+ch+"/catalog.json", catalog.MaxCatalogBytes)
	if err != nil {
		h.Error = "it did not answer (" + err.Error() + ")"
		return h
	}
	h.Millis = time.Since(start).Milliseconds()
	c, err := catalog.Parse(raw, a.now())
	if err != nil || c.Channel != ch {
		h.Error = "it serves something else at that address"
		return h
	}
	h.OK, h.Seq = true, c.Seq
	if cur.Seq > c.Seq {
		h.Behind = cur.Seq - c.Seq
	}
	for _, v := range cur.Videos[:min(len(cur.Videos), 10)] {
		h.Checked++
		if raw, err := a.get(ctx, ty, fmt.Sprintf("%s/c/%s/v/%s/manifest.json", ep, ch, v.ID), catalog.MaxManifestBytes); err == nil {
			if _, err := catalog.ParseManifest(raw, v.Manifest.SHA256, ch, v.ID); err == nil {
				h.Videos++
			}
		}
	}
	return h
}
