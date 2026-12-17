package raytube

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/apv022/raytube/internal/catalog"
)

// Visibility of a video.
const (
	Public   = "public"   // in the signed catalog, served publicly, mirrored
	Unlisted = "unlisted" // served publicly by link only; never in the catalog, never mirrored
	Private  = "private"  // only in the studio (the Sol app surface); never on the public listener
)

// Video status, in order. A video is announced only when ready (and public and due).
const (
	StatusQueued     = "queued"
	StatusProcessing = "processing"
	StatusReady      = "ready"
	StatusFailed     = "failed"
	StatusWithdrawn  = "withdrawn"
)

// Channel is one creator channel this node hosts (its key is in keys/).
type Channel struct {
	ID          string    `json:"id"`
	Handle      string    `json:"handle"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Created     time.Time `json:"created"`
	Seq         uint64    `json:"seq"`
	// Endpoints are extra base URLs (mirrors the creator lists) put in the catalog.
	Endpoints []string            `json:"endpoints"`
	Withdrawn []catalog.Withdrawn `json:"withdrawn"`
	Index     bool                `json:"index"`       // opted in to index federation
	Quota     int64               `json:"quota_bytes"` // 0 = node default
	ChatBans  []string            `json:"chat_bans,omitempty"`
	// Moderators are Sol people (by id) who may moderate this channel's chats from their own
	// Sol, through RayTube's actions. Moderation is never on the public listener.
	Moderators []string `json:"moderators,omitempty"`
}

// Caption is one caption track of a video.
type Caption struct {
	Lang  string `json:"lang"`
	Label string `json:"label"`
}

// Video is one upload or replay of a channel hosted here.
type Video struct {
	ID          string     `json:"id"`
	Channel     string     `json:"channel"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Visibility  string     `json:"visibility"`
	Status      string     `json:"status"`
	Kind        string     `json:"kind"` // vod or replay
	Error       string     `json:"error,omitempty"`
	Progress    float64    `json:"progress"`
	Created     time.Time  `json:"created"`
	PublishAt   *time.Time `json:"publish_at,omitempty"` // scheduled publishing
	Published   *time.Time `json:"published,omitempty"`  // first time it was announced
	Duration    float64    `json:"duration"`
	Width       int        `json:"width"`
	Height      int        `json:"height"`
	SrcBytes    int64      `json:"src_bytes"`
	Bytes       int64      `json:"bytes"` // published output size
	Captions    []Caption  `json:"captions"`
	CustomThumb bool       `json:"custom_thumb"`
	ManifestSHA string     `json:"manifest_sha256,omitempty"`
	Views       int64      `json:"views"`
	Egress      int64      `json:"egress_bytes"`
}

// Job is one media job; the queue is persisted, so jobs survive restarts.
type Job struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"` // transcode
	Video    string    `json:"video"`
	State    string    `json:"state"` // queued, running, done, failed
	Attempts int       `json:"attempts"`
	Created  time.Time `json:"created"`
	Started  time.Time `json:"started,omitzero"`
	Finished time.Time `json:"finished,omitzero"`
	Error    string    `json:"error,omitempty"`
	Step     string    `json:"step,omitempty"`
}

// Remote is a channel hosted elsewhere that this node follows or mirrors.
type Remote struct {
	Channel   string    `json:"channel"`
	Sources   []string  `json:"sources"` // base URLs it fetches the catalog from
	Follow    bool      `json:"follow"`
	Mirror    bool      `json:"mirror"` // keep and serve verified copies of its public videos
	MaxBytes  int64     `json:"max_bytes"`
	Bytes     int64     `json:"bytes"`
	LastSync  time.Time `json:"last_sync,omitzero"`
	LastError string    `json:"last_error,omitempty"`
	Handle    string    `json:"handle,omitempty"`
	Name      string    `json:"name,omitempty"`
	Indexed   bool      `json:"indexed"` // learned from an index peer (listed, not followed)
}

// Settings are the operator's node-wide policies.
type Settings struct {
	NodeName       string   `json:"node_name"`
	PublicListen   string   `json:"public_listen"` // loopback address of the public listener ("" = off)
	PublicURL      string   `json:"public_url"`    // how viewers reach this node (onion or https)
	ChannelQuota   int64    `json:"channel_quota_bytes"`
	NodeQuota      int64    `json:"node_quota_bytes"`
	MaxUpload      int64    `json:"max_upload_bytes"`
	MaxRenditions  int      `json:"max_renditions"`
	JobThreads     int      `json:"job_threads"`
	JobTimeoutMin  int      `json:"job_timeout_minutes"`
	IndexPeers     []string `json:"index_peers"` // nodes whose opt-in index this node imports
	ServeIndex     bool     `json:"serve_index"` // publish /index.json of opted-in channels
	MirrorMaxBytes int64    `json:"mirror_max_bytes"`
	GuestChat      bool     `json:"guest_chat"` // allow creators to turn on guest chat
	LiveIngest     bool     `json:"live_ingest"`
	RTMPListen     string   `json:"rtmp_listen"`
}

func defaultSettings() Settings {
	return Settings{NodeName: "RayTube", ChannelQuota: 20 << 30, NodeQuota: 100 << 30, MaxUpload: 4 << 30,
		MaxRenditions: 3, JobThreads: 2, JobTimeoutMin: 120, MirrorMaxBytes: 20 << 30, RTMPListen: "127.0.0.1:1935"}
}

// State is everything RayTube keeps except media files, keys and chat logs.
type State struct {
	V        int                     `json:"v"`
	Settings Settings                `json:"settings"`
	Channels map[string]*Channel     `json:"channels"`
	Videos   map[string]*Video       `json:"videos"`
	Jobs     []*Job                  `json:"jobs"`
	Remotes  map[string]*Remote      `json:"remotes"`
	Seen     map[string]catalog.Seen `json:"seen"` // replay tracking of every catalog accepted
	Streams  map[string]*Stream      `json:"streams"`
	Chatters map[string]*Chatter     `json:"chatters"`
	Egress   int64                   `json:"egress_bytes"`
}

func newState() *State {
	return &State{V: 1, Settings: defaultSettings(), Channels: map[string]*Channel{}, Videos: map[string]*Video{},
		Remotes: map[string]*Remote{}, Seen: map[string]catalog.Seen{}, Streams: map[string]*Stream{}, Chatters: map[string]*Chatter{}}
}

func loadState(path string) (*State, error) {
	s := newState()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, s); err != nil {
		return nil, err
	}
	if s.Channels == nil {
		s.Channels = map[string]*Channel{}
	}
	if s.Videos == nil {
		s.Videos = map[string]*Video{}
	}
	if s.Remotes == nil {
		s.Remotes = map[string]*Remote{}
	}
	if s.Seen == nil {
		s.Seen = map[string]catalog.Seen{}
	}
	if s.Streams == nil {
		s.Streams = map[string]*Stream{}
	}
	if s.Chatters == nil {
		s.Chatters = map[string]*Chatter{}
	}
	return s, nil
}

// writeAtomic writes b to path through a temp file and rename, with mode perm.
func writeAtomic(path string, b []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
