package raytube

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apv022/raytube/internal/catalog"
)

// ParseChannelRef reads "http(s)://node/c/<id>" or "<id>@http(s)://node" into a channel ID and a
// base URL.
func ParseChannelRef(ref string) (ch, base string, err error) {
	ref = strings.TrimSpace(ref)
	if id, b, ok := strings.Cut(ref, "@"); ok && catalog.ValidChannelID(id) {
		ch, base = id, strings.TrimRight(b, "/")
	} else {
		for _, p := range []string{"/c/", "/w/", "/l/", "/p/"} { // any page of the channel will do
			if i := strings.Index(ref, p+"rt1"); i > 0 {
				base = ref[:i]
				ch, _, _ = strings.Cut(ref[i+3:], "/")
				ch, _, _ = strings.Cut(ch, "?")
				break
			}
		}
	}
	if !catalog.ValidChannelID(ch) || !validEndpoint(base) {
		return "", "", errf("bad_request", "give a channel as http://node/c/<channel id> or <channel id>@http://node")
	}
	return ch, base, nil
}

// FollowOptions say what to keep of a remote channel.
type FollowOptions struct {
	Mirror   bool  `json:"mirror"`
	MaxBytes int64 `json:"max_bytes"`
	Offer    bool  `json:"offer"` // tell the creator this node keeps copies
	node     string
}

// Follow subscribes to a channel on another node (and mirrors it with o.Mirror).
func (a *App) Follow(ref string, o FollowOptions) (*Remote, error) {
	ch, base, err := ParseChannelRef(ref)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.st.Channels[ch] != nil {
		return nil, errf("conflict", "this channel is hosted here")
	}
	if a.blockedLocked(ch) {
		return nil, errf("conflict", "this channel is blocked here; unblock it first")
	}
	r := a.st.Remotes[ch]
	if r == nil {
		r = &Remote{Channel: ch}
		a.st.Remotes[ch] = r
	}
	if r.Indexed { // addresses an index gave are not ones the operator chose
		r.Sources = nil
	}
	if o.node != "" {
		r.Node = o.node
	} else if n := a.st.Nodes[r.Node]; n != nil {
		n.Skip = slices.DeleteFunc(n.Skip, func(x string) bool { return x == ch })
	}
	if !slices.Contains(r.Sources, base) {
		r.Sources = append([]string{base}, r.Sources...)
	}
	r.Follow, r.Indexed = true, false
	if o.Mirror {
		r.Mirror = true
		r.Offer = o.Offer
		r.MaxBytes = o.MaxBytes
		if r.MaxBytes <= 0 || r.MaxBytes > a.st.Settings.MirrorMaxBytes {
			r.MaxBytes = a.st.Settings.MirrorMaxBytes
		}
	}
	a.startSyncLocked(ch, r)
	a.save()
	return r, nil
}

// Unfollow stops following (and mirroring) a channel and deletes its mirrored files.
func (a *App) Unfollow(ch string, keepFollow bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.st.Remotes[ch]
	if r == nil {
		return errf("not_found", "not following that channel")
	}
	r.Mirror, r.Offer = false, false
	r.Bytes, r.Copies, r.Skipped = 0, 0, 0
	os.RemoveAll(a.path("mirror", ch))
	if !keepFollow {
		if n := a.st.Nodes[r.Node]; n != nil && !slices.Contains(n.Skip, ch) {
			n.Skip = append(n.Skip, ch) // following the node again must not bring it back
		}
		a.dropRemoteLocked(ch)
	}
	a.save()
	return nil
}

// dropRemoteLocked forgets a channel from elsewhere and deletes its copies. What the tracker saw
// of it stays, so an old catalog can't be replayed if it is followed again.
func (a *App) dropRemoteLocked(ch string) {
	if c := a.cancels[ch]; c != nil {
		c()
		delete(a.cancels, ch)
	}
	delete(a.st.Remotes, ch)
	delete(a.cats, ch)
	os.Remove(a.path("catalogs", ch+".json"))
	os.RemoveAll(a.path("mirror", ch))
	os.RemoveAll(a.path("art", ch))
}

func (a *App) startSyncLocked(ch string, r *Remote) {
	if a.ctx == nil || r.Indexed && !r.Follow {
		return
	}
	if c := a.cancels[ch]; c != nil {
		c()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.cancels[ch] = cancel
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.syncLoop(ctx, ch)
	}()
}

// sources is where to fetch ch from: the configured sources, then the endpoints its last
// verified catalog names (other mirrors, the new home after a move), never this node.
func (a *App) sources(ch string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	self := strings.TrimRight(a.st.Settings.PublicURL, "/")
	var out []string
	add := func(s string) {
		s = strings.TrimRight(s, "/")
		if s != "" && s != self && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if r := a.st.Remotes[ch]; r != nil {
		for _, s := range r.Sources {
			add(s)
		}
	}
	var c catalog.Catalog
	if b := a.cats[ch]; b != nil && json.Unmarshal(b, &c) == nil {
		for _, e := range c.Endpoints {
			add(e)
		}
	}
	return out
}

// syncLoop keeps a remote channel current: fetch the catalog, mirror, then hold the source's
// catalog event stream open (push, not polling) and reconnect with backoff.
func (a *App) syncLoop(ctx context.Context, ch string) {
	backoff := time.Second
	for ctx.Err() == nil {
		ok := false
		for _, src := range a.sources(ch) {
			if err := a.syncFrom(ctx, ch, src); err != nil {
				a.setRemoteError(ch, err)
				continue
			}
			ok = true
			backoff = time.Second
			// Stream updates until the source goes away.
			err := a.watch(ctx, ch, src)
			if ctx.Err() != nil {
				return
			}
			a.setRemoteError(ch, fmt.Errorf("%s: %v", src, err))
			break
		}
		if !ok {
			backoff = min(backoff*2, time.Minute)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
	}
}

func (a *App) setRemoteError(ch string, err error) {
	a.mu.Lock()
	if r := a.st.Remotes[ch]; r != nil {
		r.LastError = err.Error()
	}
	a.mu.Unlock()
}

// typedFor is the addresses the operator chose for ch, as opposed to ones learned from catalogs.
func (a *App) typedFor(ch string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.st.Remotes[ch]
	if r == nil {
		return nil
	}
	if r.Indexed {
		return append([]string{}, a.st.Settings.IndexPeers...)
	}
	return append([]string{}, r.Sources...)
}

// stallTime is how long a download or event stream may be silent before it counts as dead. A
// node that loses power never says goodbye.
const stallTime = 75 * time.Second

type stallReader struct {
	io.ReadCloser
	t      *time.Timer
	cancel context.CancelFunc
}

func (s *stallReader) Read(p []byte) (int, error) {
	n, err := s.ReadCloser.Read(p)
	s.t.Reset(stallTime)
	return n, err
}

func (s *stallReader) Close() error {
	s.t.Stop()
	err := s.ReadCloser.Close()
	s.cancel()
	return err
}

// open starts a GET whose body ends by itself when the other side goes silent.
func (a *App) open(ctx context.Context, typed []string, u, accept string) (*http.Response, error) {
	cl, err := a.clientFor(u, typed)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	t := time.AfterFunc(stallTime, cancel)
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err == nil {
		req.Header.Set("User-Agent", nodeAgent)
	} else {
		cancel()
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := cl.Do(req)
	if err != nil {
		t.Stop()
		cancel()
		return nil, err
	}
	resp.Body = &stallReader{resp.Body, t, cancel}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: %s", u, resp.Status)
	}
	return resp, nil
}

func (a *App) get(ctx context.Context, typed []string, u string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	resp, err := a.open(ctx, typed, u, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s: too large", u)
	}
	return b, nil
}

func (a *App) syncFrom(ctx context.Context, ch, src string) error {
	b, err := a.get(ctx, a.typedFor(ch), src+"/c/"+ch+"/catalog.json", catalog.MaxCatalogBytes)
	if err != nil {
		return err
	}
	if _, err := a.AcceptCatalog(ch, b); err != nil {
		return err
	}
	return a.afterCatalog(ctx, ch)
}

// afterCatalog brings pictures and copies in line with ch's current catalog.
func (a *App) afterCatalog(ctx context.Context, ch string) error {
	if c := a.knownCatalogs()[ch]; c != nil {
		a.syncArt(ctx, ch, c)
	}
	if err := a.mirror(ctx, ch); err != nil {
		return err
	}
	a.offerMirror(ctx, ch)
	return nil
}

// AcceptCatalog verifies a catalog for ch and keeps it if it is newer than what this node has.
// A tampered, replayed or equivocating catalog is refused and changes nothing.
func (a *App) AcceptCatalog(ch string, raw []byte) (bool, error) {
	c, err := catalog.Parse(raw, a.now())
	if err != nil {
		return false, err
	}
	if c.Channel != ch {
		return false, errors.New("catalog is for another channel")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.st.Channels[ch] != nil {
		return false, errors.New("channel is hosted here")
	}
	if a.blockedLocked(ch) {
		return false, errors.New("channel is blocked here")
	}
	// The signature covers the content, not its spacing. Kept on one line, it can't break out of
	// the event stream this node passes it on in.
	var one bytes.Buffer
	if err := json.Compact(&one, raw); err != nil {
		return false, err
	}
	raw = one.Bytes()
	newer, err := a.tracker.Accept(c)
	if err != nil {
		if r := a.st.Remotes[ch]; r != nil {
			r.LastError = err.Error()
		}
		a.logf("refused catalog for %s: %v", ch, err)
		return false, err
	}
	if r := a.st.Remotes[ch]; r != nil {
		r.LastSync, r.LastError = a.now().UTC(), ""
		r.Handle, r.Name, r.Closed = c.Profile.Handle, c.Profile.Name, c.Closed
	}
	if !newer && a.cats[ch] != nil {
		return false, nil
	}
	if err := writeAtomic(a.path("catalogs", ch+".json"), raw, 0o644); err != nil {
		return false, err
	}
	a.cats[ch] = raw
	a.save()
	a.bus.publish("catalog:"+ch, event{ID: itoa(c.Seq), Type: "catalog", Data: raw})
	a.studioEvent("remote", a.st.Remotes[ch])
	return true, nil
}

// watch reads src's catalog event stream for ch until it ends or goes silent.
func (a *App) watch(ctx context.Context, ch, src string) error {
	resp, err := a.open(ctx, a.typedFor(ch), src+"/c/"+ch+"/events", "text/event-stream")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), catalog.MaxCatalogBytes+1024)
	var data strings.Builder
	for sc.Scan() {
		ln := sc.Text()
		switch {
		case strings.HasPrefix(ln, "data: "):
			data.WriteString(ln[6:])
		case ln == "":
			if data.Len() > 0 {
				if newer, err := a.AcceptCatalog(ch, []byte(data.String())); err == nil && newer {
					if err := a.afterCatalog(ctx, ch); err != nil {
						a.setRemoteError(ch, err)
					}
				}
				data.Reset()
			}
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return errors.New("the connection ended")
}

// mirror brings the verified copies of ch's videos in line with its current catalog: new
// ones are fetched and checked against their digests (pins first, then newest, within the
// byte cap), and withdrawn, removed or no longer affordable ones are deleted.
func (a *App) mirror(ctx context.Context, ch string) error {
	mu, _ := a.mirrorMu.LoadOrStore(ch, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	a.mu.Lock()
	r := a.st.Remotes[ch]
	raw := a.cats[ch]
	if r == nil || !r.Mirror || raw == nil {
		a.mu.Unlock()
		return nil
	}
	budget := min(r.MaxBytes, a.st.Settings.NodeQuota-a.usageLocked("")+r.Bytes)
	if f := diskFree(a.cfg.Data); f >= 0 {
		budget = min(budget, f-diskReserve+r.Bytes)
	}
	a.mu.Unlock()
	var c catalog.Catalog
	if err := json.Unmarshal(raw, &c); err != nil {
		return err
	}
	root := a.path("mirror", ch)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	want := map[string]catalog.Entry{}
	for _, e := range c.Videos {
		want[e.ID] = e
	}
	// Delete what the catalog no longer lists (withdrawn, removed, or no longer public), and
	// downloads a crash left behind.
	ents, _ := os.ReadDir(root)
	for _, d := range ents {
		if _, ok := want[d.Name()]; !ok || !d.IsDir() {
			os.RemoveAll(filepath.Join(root, d.Name()))
		}
	}
	order := append([]catalog.Entry{}, c.Videos...)
	pinned := map[string]bool{}
	for _, p := range c.Pins {
		pinned[p] = true
	}
	sort.SliceStable(order, func(i, j int) bool { return pinned[order[i].ID] && !pinned[order[j].ID] })
	var used int64
	copies, skipped := 0, 0
	var firstErr error
	for _, e := range order {
		dir := filepath.Join(root, e.ID)
		if used+e.Bytes > budget {
			os.RemoveAll(dir) // over this mirror's cap: served from elsewhere
			skipped++
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, ".verified")); err == nil && manifestSHA(filepath.Join(dir, "manifest.json")) == e.Manifest.SHA256 {
			used += e.Bytes
			copies++
			continue
		}
		if err := a.fetchVideo(ctx, ch, e, dir); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if firstErr == nil {
				firstErr = fmt.Errorf("video %s: %w", e.ID, err)
			}
			continue
		}
		used += e.Bytes
		copies++
		a.mu.Lock()
		if r := a.st.Remotes[ch]; r != nil {
			r.Bytes, r.Copies = used, copies
			a.studioEvent("remote", r)
		}
		a.mu.Unlock()
	}
	a.mu.Lock()
	if r := a.st.Remotes[ch]; r != nil {
		r.Bytes, r.Copies, r.Skipped = used, copies, skipped
		a.studioEvent("remote", r)
	}
	a.save()
	a.mu.Unlock()
	return firstErr
}

func manifestSHA(p string) string {
	s, _, err := hashFile(p)
	if err != nil {
		return ""
	}
	return s
}

// fetchVideo downloads one video's files from any source into dir, checking every digest. Files
// an older copy already has are reused, so an edited caption doesn't move the whole video again.
func (a *App) fetchVideo(ctx context.Context, ch string, e catalog.Entry, dir string) error {
	typed := a.typedFor(ch)
	_, old, _ := manifests.get(filepath.Join(dir, "manifest.json"))
	lastErr := errors.New("no source")
	for _, src := range a.sources(ch) {
		base := src + "/c/" + ch + "/v/" + e.ID + "/"
		raw, err := a.get(ctx, typed, base+"manifest.json", catalog.MaxManifestBytes)
		if err != nil {
			lastErr = err
			continue
		}
		m, err := catalog.ParseManifest(raw, e.Manifest.SHA256, ch, e.ID)
		if err != nil {
			lastErr = err // not what the signed catalog vouches for: a stale or hostile source
			continue
		}
		var total int64
		for _, f := range m.Files {
			total += f.Size
		}
		if total > e.Bytes+int64(len(raw))+1<<20 {
			return errors.New("manifest is larger than the catalog says")
		}
		part := dir + ".part"
		os.RemoveAll(part)
		if err := os.MkdirAll(part, 0o755); err != nil {
			return err
		}
		ok := true
		for _, f := range m.Files {
			dst := filepath.Join(part, filepath.FromSlash(f.Path))
			if old[f.Path].SHA256 == f.SHA256 && reuse(filepath.Join(dir, filepath.FromSlash(f.Path)), dst, f) {
				continue
			}
			if err := a.fetchFile(ctx, ch, base+f.Path, dst, f); err != nil {
				lastErr, ok = err, false
				break
			}
		}
		if !ok {
			os.RemoveAll(part)
			continue
		}
		if err := os.WriteFile(filepath.Join(part, "manifest.json"), raw, 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(part, ".verified"), []byte(src+"\n"), 0o644); err != nil {
			return err
		}
		os.RemoveAll(dir)
		return os.Rename(part, dir)
	}
	return lastErr
}

// reuse links or copies a file whose digest is still right.
func reuse(from, to string, f catalog.File) bool {
	if sum, n, err := hashFile(from); err != nil || n != f.Size || sum != f.SHA256 {
		return false
	}
	if os.MkdirAll(filepath.Dir(to), 0o755) != nil {
		return false
	}
	return os.Link(from, to) == nil || copyFile(from, to) == nil
}

func (a *App) fetchFile(ctx context.Context, ch, u, dst string, f catalog.File) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	resp, err := a.open(ctx, a.typedFor(ch), u, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(resp.Body, f.Size+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && (n != f.Size || hex.EncodeToString(h.Sum(nil)) != f.SHA256) {
		err = fmt.Errorf("%s: digest mismatch", f.Path)
	}
	if err != nil {
		os.Remove(dst)
	}
	return err
}

// VerifyMirror re-reads every kept copy of ch. A damaged one is dropped and fetched again.
func (a *App) VerifyMirror(ctx context.Context, ch string) (bad int, err error) {
	a.mu.Lock()
	r := a.st.Remotes[ch]
	ok := r != nil && r.Mirror
	a.mu.Unlock()
	if !ok {
		return 0, errf("not_found", "not keeping copies of that channel")
	}
	ents, _ := os.ReadDir(a.path("mirror", ch))
	for _, d := range ents {
		if ctx.Err() != nil {
			return bad, ctx.Err()
		}
		dir := a.path("mirror", ch, d.Name())
		m, _, ok := manifests.get(filepath.Join(dir, "manifest.json"))
		for i := 0; ok && i < len(m.Files); i++ {
			f := m.Files[i]
			sum, n, err := hashFile(filepath.Join(dir, filepath.FromSlash(f.Path)))
			ok = err == nil && n == f.Size && sum == f.SHA256
		}
		if !ok {
			bad++
			os.RemoveAll(dir)
		}
	}
	err = a.mirror(ctx, ch)
	a.mu.Lock()
	if r := a.st.Remotes[ch]; r != nil {
		r.Checked = a.now().UTC()
		a.studioEvent("remote", r)
	}
	a.save()
	a.mu.Unlock()
	return bad, err
}

// RefreshIndex imports the opt-in indexes of the operator's index peers: each listed channel's
// catalog is fetched from its own endpoints and verified before it shows in search.
func (a *App) RefreshIndex(ctx context.Context) (int, error) {
	a.mu.Lock()
	peers := append([]string{}, a.st.Settings.IndexPeers...)
	a.mu.Unlock()
	n := 0
	var firstErr error
	for _, p := range peers {
		b, err := a.get(ctx, []string{p}, strings.TrimRight(p, "/")+"/index.json", 8<<20)
		if err != nil {
			firstErr = cmp(firstErr, err)
			continue
		}
		var idx struct {
			Type     string       `json:"type"`
			Channels []IndexEntry `json:"channels"`
		}
		if json.Unmarshal(b, &idx) != nil || idx.Type != "raytube.index" {
			firstErr = cmp(firstErr, fmt.Errorf("%s: not an index", p))
			continue
		}
		for _, e := range idx.Channels[:min(len(idx.Channels), 5000)] {
			a.mu.Lock()
			skip := a.blockedLocked(e.Channel) || a.st.Channels[e.Channel] != nil
			a.mu.Unlock()
			if skip || !catalog.ValidChannelID(e.Channel) {
				continue
			}
			for _, ep := range append(e.Endpoints[:min(len(e.Endpoints), 8)], strings.TrimRight(p, "/")) {
				if !validEndpoint(ep) {
					continue
				}
				raw, err := a.get(ctx, []string{p}, ep+"/c/"+e.Channel+"/catalog.json", catalog.MaxCatalogBytes)
				if err != nil {
					continue
				}
				a.mu.Lock()
				if a.st.Remotes[e.Channel] == nil {
					a.st.Remotes[e.Channel] = &Remote{Channel: e.Channel, Sources: []string{ep}, Indexed: true}
				}
				a.mu.Unlock()
				if _, err := a.AcceptCatalog(e.Channel, raw); err == nil {
					n++
					break
				}
			}
		}
	}
	a.mu.Lock()
	a.save()
	a.mu.Unlock()
	return n, firstErr
}

func cmp(a, b error) error {
	if a != nil {
		return a
	}
	return b
}
