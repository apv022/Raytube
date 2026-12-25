package raytube

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apv022/raytube/internal/catalog"
	"github.com/apv022/raytube/internal/media"
)

// Stream states.
const (
	LiveOff          = "off"          // created, not announced
	LiveScheduled    = "scheduled"    // announced with a start time
	LiveOn           = "live"         // a publisher is connected and media flows
	LiveReconnecting = "reconnecting" // the publisher dropped; waiting for it to come back
	LiveEnded        = "ended"
)

// reconnectGrace is how long a stream waits for its publisher to come back before it ends.
var reconnectGrace = 90 * time.Second

// Stream is one livestream of a channel. Its ingest key is shown once and kept only as a hash.
type Stream struct {
	ID          string     `json:"id"`
	Channel     string     `json:"channel"`
	Title       string     `json:"title"`
	Visibility  string     `json:"visibility"` // public or unlisted
	State       string     `json:"state"`
	Scheduled   *time.Time `json:"scheduled,omitempty"`
	Replay      bool       `json:"replay"` // record and publish a replay when it ends (creator opt-in)
	Key         string     `json:"-"`
	KeyHash     string     `json:"key_hash,omitempty"`
	KeyIssued   time.Time  `json:"key_issued,omitzero"`
	Started     *time.Time `json:"started,omitempty"`
	Ended       *time.Time `json:"ended,omitempty"`
	DroppedAt   *time.Time `json:"dropped_at,omitempty"`
	ReplayVideo string     `json:"replay_video,omitempty"`
	Chat        ChatConfig `json:"chat"`
	Health      Health     `json:"health"`
	Created     time.Time  `json:"created"`
}

// Health is what the control room shows about ingest.
type Health struct {
	Online      bool      `json:"online"`
	Kbps        int       `json:"kbps"`
	Tracks      []string  `json:"tracks,omitempty"`
	Readers     uint64    `json:"readers"`
	FrameErrors uint64    `json:"frame_errors"`
	Reconnects  int       `json:"reconnects"`
	Since       time.Time `json:"since,omitzero"`
	bytes       uint64
	at          time.Time
}

var streamIDRe = regexp.MustCompile(`^[a-z2-7]{16}$`)

// liveServer runs mediamtx (an established, pinned ingest server) with a generated config:
// RTMP ingest on the operator's address (loopback unless they choose otherwise), HLS and API
// on loopback behind an internal password, and every publish or read checked by RayTube's
// auth hook. The public listener proxies HLS for live public streams only.
type liveServer struct {
	a        *App
	mu       sync.Mutex
	cmd      *exec.Cmd
	secret   string // internal reader/API password (memory only)
	authLn   net.Listener
	hlsAddr  string
	apiAddr  string
	cfgPath  string
	running  bool
	err      string
	mon      chan struct{}
	proxy    *httputil.ReverseProxy
	cancel   context.CancelFunc
	exited   chan struct{}
	rtmpAddr string
}

func newLiveServer(a *App) *liveServer {
	return &liveServer{a: a, mon: make(chan struct{}, 1)}
}

func freePort() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer ln.Close()
	return ln.Addr().String(), nil
}

// MediaMTXVersion is the ingest server version RayTube is tested with.
const MediaMTXVersion = "v1.22.1"

func (l *liveServer) binary() (string, error) {
	p := l.a.cfg.MediaMTX
	if p == "" {
		p = "mediamtx"
	}
	return exec.LookPath(p)
}

// start launches mediamtx if the operator enabled live.
func (l *liveServer) start(ctx context.Context) error {
	l.a.mu.Lock()
	enabled := l.a.st.Settings.LiveIngest
	rtmp := l.a.st.Settings.RTMPListen
	l.a.mu.Unlock()
	if !enabled {
		l.setErr("live ingest is off (operator setting)")
		return nil
	}
	bin, err := l.binary()
	if err != nil {
		l.setErr("mediamtx " + MediaMTXVersion + " is not installed")
		return errors.New("mediamtx not found; see README (live)")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.running {
		return nil
	}
	l.secret = randHex(24)
	if l.authLn, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		return err
	}
	go func() { _ = http.Serve(l.authLn, http.HandlerFunc(l.auth)) }()
	if l.hlsAddr, err = freePort(); err != nil {
		return err
	}
	if l.apiAddr, err = freePort(); err != nil {
		return err
	}
	l.rtmpAddr = rtmp
	dir := l.a.path("live")
	if err := os.MkdirAll(filepath.Join(dir, "rec"), 0o700); err != nil {
		return err
	}
	l.cfgPath = filepath.Join(dir, "mediamtx.yml")
	if err := l.writeConfigLocked(); err != nil {
		return err
	}
	cctx, cancel := context.WithCancel(ctx)
	l.cancel = cancel
	cmd := exec.CommandContext(cctx, bin, l.cfgPath)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	logw := &lineLogger{logf: l.a.logf, prefix: "mediamtx: "}
	cmd.Stdout, cmd.Stderr = logw, logw
	cmd.WaitDelay = 3 * time.Second
	wait, err := media.StartChild(cmd) // it goes when RayTube goes, even on a crash
	if err != nil {
		cancel()
		return err
	}
	l.cmd, l.running, l.err = cmd, true, ""
	exited := make(chan struct{})
	l.exited = exited
	u, _ := url.Parse("http://" + l.hlsAddr)
	l.proxy = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(u)
			// RayTube's public listener is mediamtx's only HLS client, so it talks to it as a
			// CDN: one shared session per stream and plain playlist URLs.
			pr.Out.Header.Set("Authorization", "Bearer "+l.secret)
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("X-Forwarded-For")
		},
		ModifyResponse: func(r *http.Response) error {
			r.Header.Del("Set-Cookie")
			r.Header.Del("Server")
			r.Header.Set("Access-Control-Allow-Origin", "*")
			return nil
		},
		FlushInterval: -1,
	}
	go func() {
		err := <-wait
		l.mu.Lock()
		l.running = false
		if cctx.Err() == nil {
			l.err = fmt.Sprintf("mediamtx exited: %v", err)
		}
		close(exited)
		l.mu.Unlock()
	}()
	l.a.wg.Add(1)
	go l.monitor(cctx)
	l.a.logf("live: mediamtx %s, RTMP ingest on %s", MediaMTXVersion, rtmp)
	return nil
}

func (l *liveServer) setErr(s string) {
	l.mu.Lock()
	l.err = s
	l.mu.Unlock()
}

func (l *liveServer) stop() {
	l.mu.Lock()
	cancel, exited, ln := l.cancel, l.exited, l.authLn
	l.cancel, l.exited, l.authLn = nil, nil, nil
	l.mu.Unlock()
	if cancel != nil {
		cancel()
		<-exited
	}
	if ln != nil {
		ln.Close()
	}
}

// writeConfigLocked writes mediamtx's config (JSON is valid YAML). mediamtx reloads it when
// it changes, so turning replay recording on or off for a stream needs no restart.
func (l *liveServer) writeConfigLocked() error {
	paths := map[string]any{}
	l.a.mu.Lock()
	for _, s := range l.a.st.Streams {
		if s.State != LiveEnded {
			paths[s.ID] = map[string]any{"record": s.Replay}
		}
	}
	l.a.mu.Unlock()
	cfg := map[string]any{
		"logLevel": "warn", "logDestinations": []string{"stdout"},
		"readTimeout": "10s", "writeTimeout": "10s",
		"authMethod": "http", "authHTTPAddress": "http://" + l.authLn.Addr().String() + "/auth",
		"authHTTPExclude": []any{},
		"api":             true, "apiAddress": l.apiAddr,
		"metrics": false, "pprof": false, "playback": false,
		"rtsp": false, "webrtc": false, "srt": false, "moq": false,
		"rtmp": true, "rtmpAddress": l.rtmpAddr, "rtmpEncryption": "no",
		"hls": true, "hlsAddress": l.hlsAddr, "hlsCDNSecret": l.secret, "hlsAlwaysRemux": true, "hlsVariant": "mpegts",
		"hlsSegmentCount": 7, "hlsSegmentDuration": "1s", "hlsAllowOrigins": []string{},
		"pathDefaults": map[string]any{
			"record": false, "recordFormat": "mpegts", "recordSegmentDuration": "1h",
			"recordPath":        filepath.Join(l.a.path("live", "rec"), "%path", "%Y-%m-%d_%H-%M-%S-%f%z"),
			"overridePublisher": true, "maxReaders": 0,
		},
		"paths": paths,
	}
	b, _ := json.MarshalIndent(cfg, "", " ")
	return writeAtomic(l.cfgPath, b, 0o600)
}

func (l *liveServer) reload() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.running {
		if err := l.writeConfigLocked(); err != nil {
			l.a.logf("live config: %v", err)
		}
	}
}

// authReq is mediamtx's HTTP auth request.
type authReq struct {
	IP       string `json:"ip"`
	User     string `json:"user"`
	Password string `json:"password"`
	Action   string `json:"action"`
	Path     string `json:"path"`
	Protocol string `json:"protocol"`
	Query    string `json:"query"`
}

// auth decides every mediamtx request: publish needs the stream's current key; read and api
// need the internal password (only RayTube's own proxy and monitor have it).
func (l *liveServer) auth(w http.ResponseWriter, r *http.Request) {
	var q authReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&q); err != nil {
		http.Error(w, "bad", 400)
		return
	}
	ok := false
	switch q.Action {
	case "read", "api":
		ok = q.User == "raytube" && subtle.ConstantTimeCompare([]byte(q.Password), []byte(l.secret)) == 1
	case "publish":
		key := q.Password
		if key == "" {
			if v, err := url.ParseQuery(q.Query); err == nil {
				key = v.Get("key")
			}
		}
		ok = l.a.livePublishAllowed(q.Path, key)
	}
	if !ok {
		http.Error(w, "denied", 401)
		return
	}
	if q.Action == "publish" {
		select {
		case l.mon <- struct{}{}:
		default:
		}
	}
	w.WriteHeader(200)
}

func hashKey(k string) string {
	s := sha256.Sum256([]byte(k))
	return hex.EncodeToString(s[:])
}

func (a *App) livePublishAllowed(path, key string) bool {
	if !streamIDRe.MatchString(path) || key == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.st.Streams[path]
	if s == nil || s.KeyHash == "" || s.State == LiveEnded {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hashKey(key)), []byte(s.KeyHash)) == 1
}

// monitor watches ingest state through mediamtx's API: every 2 s while a stream is live or
// expected, idle otherwise (woken by a publish).
func (l *liveServer) monitor(ctx context.Context) {
	defer l.a.wg.Done()
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	// A publish is authorized a moment before its path goes online, so after each publish
	// keep polling for a while even if nothing looks live yet.
	var until time.Time
	for {
		active := l.check(ctx) || time.Now().Before(until)
		if active {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			case <-l.mon:
				until = time.Now().Add(30 * time.Second)
			}
		} else {
			select {
			case <-ctx.Done():
				return
			case <-l.mon:
				until = time.Now().Add(30 * time.Second)
			}
		}
	}
}

type mtxPath struct {
	Name     string `json:"name"`
	Online   bool   `json:"online"`
	Inbound  uint64 `json:"inboundBytes"`
	Readers  uint64 `json:"readerCount"`
	FrameErr uint64 `json:"inboundFramesInError"`
	Source   *struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	} `json:"source"`
	Tracks []struct {
		Codec string `json:"codec"`
	} `json:"tracks2"`
}

func (l *liveServer) api(ctx context.Context, method, p string, out any) error {
	l.mu.Lock()
	addr, sec := l.apiAddr, l.secret
	l.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, method, "http://"+addr+p, nil)
	req.SetBasicAuth("raytube", sec)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return errors.New(resp.Status)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// check updates every stream's state from mediamtx; it reports whether anything needs watching.
func (l *liveServer) check(ctx context.Context) bool {
	var list struct {
		Items []mtxPath `json:"items"`
	}
	if err := l.api(ctx, "GET", "/v3/paths/list", &list); err != nil {
		return true // not up yet; try again shortly
	}
	byName := map[string]mtxPath{}
	for _, p := range list.Items {
		byName[p.Name] = p
	}
	a := l.a
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	active := false
	changed := map[string]bool{}
	var ended []*Stream
	for _, s := range a.st.Streams {
		if s.State == LiveEnded || s.State == LiveOff && s.KeyHash == "" {
			continue
		}
		p, ok := byName[s.ID]
		online := ok && p.Online
		h := &s.Health
		if online {
			if !h.at.IsZero() && p.Inbound >= h.bytes {
				if dt := now.Sub(h.at).Seconds(); dt > 0.5 {
					h.Kbps = int(float64(p.Inbound-h.bytes) * 8 / 1000 / dt)
				}
			}
			h.bytes, h.at = p.Inbound, now
			h.Readers, h.FrameErrors = p.Readers, p.FrameErr
			h.Tracks = nil
			for _, t := range p.Tracks {
				h.Tracks = append(h.Tracks, t.Codec)
			}
		}
		switch {
		case online && s.State != LiveOn:
			if s.State == LiveReconnecting {
				h.Reconnects++
			}
			if s.Started == nil {
				t := now.UTC()
				s.Started = &t
			}
			s.State, s.DroppedAt = LiveOn, nil
			h.Online, h.Since = true, now
			changed[s.Channel] = true
			a.liveEvent(s)
		case !online && s.State == LiveOn:
			t := now
			s.State, s.DroppedAt = LiveReconnecting, &t
			h.Online, h.Kbps, h.at = false, 0, time.Time{}
			a.liveEvent(s)
		case !online && s.State == LiveReconnecting && s.DroppedAt != nil && now.Sub(*s.DroppedAt) > reconnectGrace:
			ended = append(ended, s)
		}
		if s.State == LiveOn || s.State == LiveReconnecting {
			active = true
		}
		if online {
			a.liveEvent(s)
		}
	}
	for _, s := range ended {
		a.endStreamLocked(s)
		changed[s.Channel] = true
	}
	for ch := range changed {
		_ = a.republishLocked(ch)
	}
	if len(changed) > 0 {
		a.save()
	}
	return active
}

func (a *App) liveEvent(s *Stream) {
	b, _ := json.Marshal(map[string]any{"id": s.ID, "state": s.State, "health": s.Health, "title": s.Title, "replay_video": a.readyReplayLocked(s)})
	a.bus.publish("live:"+s.ID, event{Type: "state", Data: b})
	a.bus.publish("studio", event{Type: "stream", Data: b})
}

// NewStream is what a creator gives to set up a livestream.
type NewStream struct {
	Channel    string     `json:"channel"`
	Title      string     `json:"title"`
	Visibility string     `json:"visibility"`
	Scheduled  *time.Time `json:"scheduled"`
	Replay     bool       `json:"replay"`
	Chat       ChatConfig `json:"chat"`
}

// CreateStream sets up a livestream and issues its ingest key (returned once).
func (a *App) CreateStream(ns NewStream) (*Stream, string, error) {
	if ns.Visibility == "" {
		ns.Visibility = Public
	}
	if ns.Visibility != Public && ns.Visibility != Unlisted {
		return nil, "", errf("bad_request", "a livestream is public or unlisted")
	}
	if err := checkText(ns.Title, 1, 120, "title"); err != nil {
		return nil, "", err
	}
	if err := a.checkChat(&ns.Chat); err != nil {
		return nil, "", err
	}
	a.mu.Lock()
	if a.st.Channels[ns.Channel] == nil {
		a.mu.Unlock()
		return nil, "", errf("not_found", "no such channel")
	}
	key := randHex(20)
	s := &Stream{ID: catalog.NewVideoID(), Channel: ns.Channel, Title: strings.TrimSpace(ns.Title), Visibility: ns.Visibility,
		State: LiveOff, Replay: ns.Replay, KeyHash: hashKey(key), KeyIssued: a.now().UTC(), Chat: ns.Chat, Created: a.now().UTC()}
	if ns.Scheduled != nil {
		t := ns.Scheduled.UTC()
		s.Scheduled, s.State = &t, LiveScheduled
	}
	a.st.Streams[s.ID] = s
	if err := a.republishLocked(s.Channel); err != nil {
		a.mu.Unlock()
		return nil, "", err
	}
	a.save()
	a.mu.Unlock()
	a.live.reload()
	return s, key, nil
}

// StreamPatch changes a stream; nil fields stay.
type StreamPatch struct {
	Title      *string     `json:"title"`
	Visibility *string     `json:"visibility"`
	Scheduled  *time.Time  `json:"scheduled"`
	Replay     *bool       `json:"replay"`
	Chat       *ChatConfig `json:"chat"`
}

// UpdateStream applies p (title, visibility, schedule, replay, chat) and tells viewers.
func (a *App) UpdateStream(id string, p StreamPatch) (*Stream, error) {
	if p.Chat != nil {
		if err := a.checkChat(p.Chat); err != nil {
			return nil, err
		}
	}
	a.mu.Lock()
	s := a.st.Streams[id]
	if s == nil {
		a.mu.Unlock()
		return nil, errf("not_found", "no such stream")
	}
	if p.Title != nil {
		if err := checkText(*p.Title, 1, 120, "title"); err != nil {
			a.mu.Unlock()
			return nil, err
		}
		s.Title = strings.TrimSpace(*p.Title)
	}
	if p.Visibility != nil {
		if *p.Visibility != Public && *p.Visibility != Unlisted {
			a.mu.Unlock()
			return nil, errf("bad_request", "a livestream is public or unlisted")
		}
		s.Visibility = *p.Visibility
	}
	if p.Scheduled != nil {
		t := p.Scheduled.UTC()
		s.Scheduled = &t
		if s.State == LiveOff {
			s.State = LiveScheduled
		}
	}
	if p.Replay != nil {
		s.Replay = *p.Replay
	}
	if p.Chat != nil {
		s.Chat = *p.Chat
		a.chat.configChanged(s)
	}
	_ = a.republishLocked(s.Channel)
	a.save()
	a.liveEvent(s)
	a.mu.Unlock()
	a.live.reload()
	return s, nil
}

// RotateStreamKey issues a new ingest key and disconnects whoever holds the old one.
func (a *App) RotateStreamKey(id string) (string, error) {
	a.mu.Lock()
	s := a.st.Streams[id]
	if s == nil || s.State == LiveEnded {
		a.mu.Unlock()
		return "", errf("not_found", "no such stream")
	}
	key := randHex(20)
	s.KeyHash, s.KeyIssued = hashKey(key), a.now().UTC()
	a.save()
	a.mu.Unlock()
	a.live.kick(id)
	return key, nil
}

// RevokeStreamKey removes the ingest key (no one can publish) and disconnects the publisher.
func (a *App) RevokeStreamKey(id string) error {
	a.mu.Lock()
	s := a.st.Streams[id]
	if s == nil {
		a.mu.Unlock()
		return errf("not_found", "no such stream")
	}
	s.KeyHash = ""
	a.save()
	a.mu.Unlock()
	a.live.kick(id)
	return nil
}

func (l *liveServer) kick(id string) {
	ctx := context.Background()
	var p mtxPath
	if err := l.api(ctx, "GET", "/v3/paths/get/"+id, &p); err != nil || p.Source == nil {
		return
	}
	switch p.Source.Type {
	case "rtmpConn", "rtmpsConn":
		_ = l.api(ctx, "POST", "/v3/rtmpconns/kick/"+p.Source.ID, nil)
	}
}

// StopStream ends a livestream: the publisher is disconnected, the key stops working, and a
// replay is queued when the creator opted in.
func (a *App) StopStream(id string) (*Stream, error) {
	a.mu.Lock()
	s := a.st.Streams[id]
	if s == nil {
		a.mu.Unlock()
		return nil, errf("not_found", "no such stream")
	}
	if s.State == LiveEnded {
		a.mu.Unlock()
		return s, nil
	}
	a.endStreamLocked(s)
	_ = a.republishLocked(s.Channel)
	a.save()
	a.mu.Unlock()
	a.live.kick(id)
	a.live.reload()
	return s, nil
}

func (a *App) endStreamLocked(s *Stream) {
	t := a.now().UTC()
	s.State, s.Ended, s.KeyHash = LiveEnded, &t, ""
	s.Health.Online, s.Health.Kbps = false, 0
	a.liveEvent(s)
	if s.Replay && s.Started != nil {
		go a.queueReplay(s.ID)
	}
}

// queueReplay joins the stream's recorded segments into one original and queues it like an
// upload (visibility as the stream's, kind replay).
func (a *App) queueReplay(id string) {
	time.Sleep(2 * time.Second) // let mediamtx close the last segment
	a.mu.Lock()
	s := a.st.Streams[id]
	if s == nil {
		a.mu.Unlock()
		return
	}
	nv := NewVideo{Channel: s.Channel, Title: s.Title + " (replay)", Visibility: s.Visibility}
	a.mu.Unlock()
	dir := a.path("live", "rec", id)
	ents, _ := os.ReadDir(dir)
	var files []string
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".ts") {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		a.logf("replay %s: nothing was recorded", id)
		return
	}
	vid := catalog.NewVideoID()
	out, err := os.OpenFile(a.srcPath(vid), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		a.logf("replay %s: %v", id, err)
		return
	}
	var n int64
	for _, f := range files {
		in, err := os.Open(f)
		if err != nil {
			continue
		}
		c, _ := io.Copy(out, in)
		n += c
		in.Close()
	}
	out.Close()
	os.RemoveAll(dir)
	v, err := a.queueVideo(vid, nv, n, "replay")
	if err != nil {
		a.logf("replay %s: %v", id, err)
		return
	}
	a.mu.Lock()
	if s := a.st.Streams[id]; s != nil {
		s.ReplayVideo = v.ID
	}
	a.save()
	a.mu.Unlock()
}

// readyReplayLocked is the stream's replay video once it can be watched, else "".
func (a *App) readyReplayLocked(s *Stream) string {
	if v := a.st.Videos[s.ReplayVideo]; v != nil && v.Status == StatusReady {
		return s.ReplayVideo
	}
	return ""
}

// DeleteStream removes an ended or unused stream and its chat log.
func (a *App) DeleteStream(id string) error {
	a.mu.Lock()
	s := a.st.Streams[id]
	if s == nil {
		a.mu.Unlock()
		return errf("not_found", "no such stream")
	}
	if s.State == LiveOn || s.State == LiveReconnecting {
		a.mu.Unlock()
		return errf("conflict", "stop the stream first")
	}
	delete(a.st.Streams, id)
	_ = a.republishLocked(s.Channel)
	a.save()
	a.mu.Unlock()
	a.chat.drop(id)
	a.live.reload()
	return nil
}

// publicStream returns a stream viewers may see (public or unlisted, not off).
func (a *App) publicStream(ch, id string) (*Stream, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.st.Streams[id]
	if s == nil || s.Channel != ch || s.State == LiveOff || s.Visibility == Private {
		return nil, false
	}
	c := *s
	return &c, true
}

var liveFileRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,80}$`)

// servePublic proxies a live public stream's HLS from mediamtx. Only playlists and segments of
// a stream that is live (or reconnecting) pass; ingest, API and other paths never do.
func (l *liveServer) servePublic(w http.ResponseWriter, r *http.Request) {
	ch, id, file := r.PathValue("ch"), r.PathValue("sid"), r.PathValue("file")
	s, ok := l.a.publicStream(ch, id)
	if !ok || (s.State != LiveOn && s.State != LiveReconnecting) || !liveFileRe.MatchString(file) ||
		!(strings.HasSuffix(file, ".m3u8") || strings.HasSuffix(file, ".ts") || strings.HasSuffix(file, ".mp4")) {
		http.NotFound(w, r)
		return
	}
	l.proxyHLS(w, r, id, file, true)
}

// previewHLS is the studio's own preview of any of its streams, private ones included.
func (l *liveServer) previewHLS(w http.ResponseWriter, r *http.Request) {
	id, file := r.PathValue("sid"), r.PathValue("file")
	l.a.mu.Lock()
	s := l.a.st.Streams[id]
	on := s != nil && (s.State == LiveOn || s.State == LiveReconnecting)
	l.a.mu.Unlock()
	if !on || !liveFileRe.MatchString(file) {
		http.NotFound(w, r)
		return
	}
	l.proxyHLS(w, r, id, file, false)
}

func (l *liveServer) proxyHLS(w http.ResponseWriter, r *http.Request, id, file string, count bool) {
	l.mu.Lock()
	p, running := l.proxy, l.running
	l.mu.Unlock()
	if !running {
		http.Error(w, "live is unavailable", 503)
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/" + id + "/" + file
	r2.URL.RawQuery = ""
	cw := &countingWriter{ResponseWriter: w}
	p.ServeHTTP(cw, r2)
	if !count {
		return
	}
	l.a.meter.add(l.a.now(), cw.n)
	l.a.mu.Lock()
	l.a.st.Egress += cw.n
	l.a.mu.Unlock()
}

func (a *App) apiLive(w http.ResponseWriter, r *http.Request) {
	s, ok := a.publicStream(r.PathValue("ch"), r.PathValue("sid"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	c := a.knownCatalogs()[s.Channel]
	a.mu.Lock()
	replay := a.readyReplayLocked(s)
	a.mu.Unlock()
	out := map[string]any{"id": s.ID, "channel": s.Channel, "title": s.Title, "state": s.State, "scheduled": s.Scheduled,
		"started": s.Started, "chat": s.Chat.public(), "replay": s.Replay, "replay_video": replay}
	if c != nil {
		out["profile"] = c.Profile
	}
	writeJSON(w, out)
}

// LiveStatus is the operator's view of live ingest.
func (l *liveServer) status() map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	return map[string]any{"running": l.running, "error": l.err, "rtmp": l.rtmpAddr, "version": MediaMTXVersion}
}

// lineLogger passes a child's output to logf one line at a time.
type lineLogger struct {
	logf   func(string, ...any)
	prefix string
	buf    []byte
	mu     sync.Mutex
}

func (l *lineLogger) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	for {
		i := strings.IndexByte(string(l.buf), '\n')
		if i < 0 {
			break
		}
		l.logf("%s%s", l.prefix, strings.TrimSpace(string(l.buf[:i])))
		l.buf = l.buf[i+1:]
	}
	if len(l.buf) > 4096 {
		l.buf = l.buf[:0]
	}
	return len(p), nil
}
