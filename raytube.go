// Package raytube is RayTube, a Sol-native, creator-owned video platform: creators publish
// videos and livestreams from their own node, signed with a channel key whose ID never changes;
// anyone watches through a separate read-only public listener (published as a Tor onion by
// Sol) with no account; other nodes follow, index and mirror channels by verifying the signed
// catalog and the media digests.
//
// Two surfaces, never mixed:
//   - The studio (Handler): the Sol app UI and actions on SOL_APP_LISTEN, reached only through
//     the Sol daemon, which authenticates the caller. Uploads, edits, keys, moderation, live
//     credentials and operator settings live here.
//   - The public listener (PublicHandler): its own loopback port, opt-in. GET/HEAD only for
//     pages, catalogs and media, and only for files a published manifest lists; plus live chat
//     reading and, when a creator turns chat on, chat posting. No uploads, no admin.
package raytube

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/apv022/raytube/internal/catalog"
	"github.com/apv022/raytube/internal/media"
	"github.com/apv022/sol/sdk/go/sol"
)

// AppID is RayTube's Sol app id.
const AppID = "raytube"

// Config sets up an App.
type Config struct {
	// Data is the directory RayTube keeps everything in (SOL_APP_DATA under Sol).
	Data string
	// API is the Sol app API, for publishing the public onion; nil in tests and demos.
	API sol.API
	// Logf logs; never passed secrets, keys, credentials or chat text.
	Logf func(format string, args ...any)
	// Now is the clock (tests); nil means time.Now.
	Now func() time.Time
	// Tools are FFmpeg; nil means detect at Start.
	Tools *media.Tools
	// MediaMTX is the path of the mediamtx binary for live ingest ("" = look on PATH).
	MediaMTX string
	// Socks is a SOCKS5 proxy (Tor) for fetching .onion catalogs and media.
	Socks string
	// HTTPClient overrides the client for federation fetches (tests).
	HTTPClient *http.Client
	// Workers is how many media jobs run at once (default 1).
	Workers int
	// Editor is another device of the owner that the installer lets open the Studio. It is
	// copied into the settings once; after that the settings decide.
	Editor      string
	EditorSeed  string            // tells one install from the next, so a device turned off in the Studio stays off until --allow is given again
	DeviceNames map[string]string // names of the owner\'s devices, as the installer saw them
}

// App is one RayTube node.
type App struct {
	cfg  Config
	logf func(string, ...any)
	now  func() time.Time

	mu      sync.Mutex
	st      *State
	keys    map[string]ed25519.PrivateKey
	tracker *catalog.Tracker
	cats    map[string][]byte // signed catalog bytes by channel: own and accepted remote ones

	bus         *broker
	wake        chan struct{} // job queue
	sched       *time.Timer
	tools       *media.Tools
	client      *http.Client // fetches addresses the operator gave
	guarded     *http.Client // fetches learned addresses: never private ones
	live        *liveServer
	chat        *chatRooms
	comments    *commentStore
	partials    *partials
	cancels     map[string]context.CancelFunc // remote sync loops
	parsed      map[string]parsedCatalog
	offered     map[string]time.Time // when each mirrored channel's creator was last told
	mirrorMu    sync.Map             // channel -> *sync.Mutex: one mirror pass at a time
	auditMu     sync.Mutex
	meter       egressMeter
	libMu       sync.Mutex
	localDevice string               // this machine's Sol device ID; "local" outside Sol
	askers      map[string]time.Time // my other devices that tried to open the Studio

	ctx    context.Context
	stop   context.CancelFunc
	wg     sync.WaitGroup
	public *http.Server
}

// New opens (or creates) a node in cfg.Data.
func New(cfg Config) (*App, error) {
	if cfg.Data == "" {
		return nil, errors.New("raytube: no data directory")
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Workers <= 0 {
		cfg.Workers = 1
	}
	for _, d := range []string{"", "keys", "upload", "chat", "comments"} {
		if err := os.MkdirAll(filepath.Join(cfg.Data, d), 0o700); err != nil {
			return nil, err
		}
	}
	for _, d := range []string{"media", "mirror", "catalogs", "art"} {
		if err := os.MkdirAll(filepath.Join(cfg.Data, d), 0o755); err != nil {
			return nil, err
		}
	}
	st, err := loadState(filepath.Join(cfg.Data, "state.json"))
	if err != nil {
		return nil, fmt.Errorf("raytube: state: %w", err)
	}
	a := &App{cfg: cfg, logf: cfg.Logf, now: cfg.Now, st: st,
		bus: newBroker(), wake: make(chan struct{}, 1), tools: cfg.Tools, partials: &partials{busy: map[string]bool{}},
		cancels: map[string]context.CancelFunc{}, offered: map[string]time.Time{}, askers: map[string]time.Time{}}
	if _, err := normalizeSocks(cfg.Socks); err != nil {
		return nil, fmt.Errorf("raytube: %w", err)
	}
	a.makeClients()
	if cfg.HTTPClient != nil {
		a.client, a.guarded = cfg.HTTPClient, cfg.HTTPClient
	}
	if err := a.openLocked(); err != nil {
		return nil, err
	}
	if cfg.API == nil {
		a.localDevice = "local"
	}
	a.chat = newChatRooms(a)
	a.comments = newComments(a)
	a.live = newLiveServer(a)
	return a, a.saveLocked()
}

// openLocked reads what goes with a.st from disk: channel keys and catalogs.
func (a *App) openLocked() error {
	a.keys, a.cats, a.parsed = map[string]ed25519.PrivateKey{}, map[string][]byte{}, map[string]parsedCatalog{}
	a.tracker = catalog.NewTracker(a.st.Seen)
	for id := range a.st.Channels {
		k, err := a.loadKey(id)
		if err != nil {
			return fmt.Errorf("raytube: channel %s: %w", id, err)
		}
		a.keys[id] = k
	}
	ents, _ := os.ReadDir(a.path("catalogs"))
	for _, e := range ents {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !catalog.ValidChannelID(id) {
			continue
		}
		if b, err := os.ReadFile(a.path("catalogs", e.Name())); err == nil {
			a.cats[id] = b
		}
	}
	// Jobs that were running when RayTube stopped run again.
	for _, j := range a.st.Jobs {
		if j.State == "running" {
			j.State = "queued"
			j.Step = "restarted"
		}
	}
	for _, v := range a.st.Videos {
		if v.Status == StatusProcessing {
			v.Status = StatusQueued
		}
	}
	return nil
}

// saveLocked persists the state; a.mu must be held (or the App not yet shared).
func (a *App) saveLocked() error {
	a.st.Seen = a.tracker.Snapshot()
	b, err := json.MarshalIndent(a.st, "", " ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(a.cfg.Data, "state.json"), b, 0o600)
}

func (a *App) save() {
	if err := a.saveLocked(); err != nil {
		a.logf("save state: %v", err)
	}
}

func (a *App) path(p ...string) string { return filepath.Join(append([]string{a.cfg.Data}, p...)...) }

func (a *App) keyPath(id string) string { return a.path("keys", id+".key") }

func (a *App) loadKey(id string) (ed25519.PrivateKey, error) { return readKey(a.keyPath(id), id) }

func readKey(path, id string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("bad key file")
	}
	k := ed25519.NewKeyFromSeed(seed)
	if catalog.ChannelID(k.Public().(ed25519.PublicKey)) != id {
		return nil, errors.New("key does not match channel id")
	}
	return k, nil
}

func (a *App) storeKey(k ed25519.PrivateKey) (string, error) {
	id := catalog.ChannelID(k.Public().(ed25519.PublicKey))
	return id, writeAtomic(a.keyPath(id), []byte(hex.EncodeToString(k.Seed())+"\n"), 0o600)
}

// Start begins media workers, scheduled publishing, remote sync and (if configured) live.
// It does not open the public listener; see ServePublic.
func (a *App) Start(ctx context.Context) error {
	// New uploads use the same scratch suffix as abandoned files. Finish the
	// crash sweep before any worker or listener can begin writing fresh data.
	a.sweepUploads()
	a.ctx, a.stop = context.WithCancel(ctx)
	a.learnDevice(a.ctx)
	if a.tools == nil {
		t, err := media.Detect(a.ctx)
		if err != nil {
			a.logf("media: %v (uploads will wait until FFmpeg is installed)", err)
		} else {
			a.tools = t
			a.logf("media: %s, encoder %s, sandbox %s", t.Version, t.Encoder, t.Sandbox)
		}
	}
	for i := 0; i < a.cfg.Workers; i++ {
		a.wg.Add(1)
		go a.worker()
	}
	a.mu.Lock()
	for id := range a.st.Channels {
		if _, ok := a.cats[id]; !ok {
			_ = a.republishLocked(id)
		}
	}
	a.scheduleLocked()
	for id, r := range a.st.Remotes {
		a.startSyncLocked(id, r)
	}
	listenSetting := a.st.Settings.PublicListen
	a.mu.Unlock()
	listen := listenSetting
	a.kick()
	a.wg.Add(1)
	go a.housekeeping()
	if listen != "" {
		if addr, err := a.ServePublic(listen); err != nil {
			a.logf("public listener: %v", err)
		} else {
			a.logf("public listener on http://%s", addr)
		}
	}
	if err := a.live.start(a.ctx); err != nil {
		a.logf("live: %v", err)
	}
	return nil
}

// Stop ends everything Start began and closes the public listener.
func (a *App) Stop() {
	if a.stop != nil {
		a.stop()
	}
	a.closePublic()
	a.live.stop()
	a.wg.Wait()
	a.mu.Lock()
	if a.sched != nil {
		a.sched.Stop()
	}
	a.save()
	a.mu.Unlock()
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// errf is a Sol error with a code the UI and CLI show.
func errf(code, format string, args ...any) error {
	return sol.Errorf(code, fmt.Sprintf(format, args...))
}
