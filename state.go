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

	Support      string         `json:"support,omitempty"`
	Links        []catalog.Link `json:"links,omitempty"`
	Avatar       *catalog.File  `json:"avatar,omitempty"`
	Banner       *catalog.File  `json:"banner,omitempty"`
	Playlists    []*Playlist    `json:"playlists,omitempty"`
	Comments     string         `json:"comments,omitempty"` // default comment policy of its videos
	BlockedWords []string       `json:"blocked_words,omitempty"`
	Offers       []MirrorOffer  `json:"offers,omitempty"` // nodes that say they keep copies
	Closed       bool           `json:"closed,omitempty"` // deleted: only its final catalog is served
}

// Playlist is a creator's ordered list of the channel's videos. Hidden ones stay in the studio.
type Playlist struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Videos      []string `json:"videos"`
	Hidden      bool     `json:"hidden"`
}

// MirrorOffer is a node's unverified claim that it keeps copies of a channel.
type MirrorOffer struct {
	Endpoint string    `json:"endpoint"`
	At       time.Time `json:"at"`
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

	Tags       []string          `json:"tags,omitempty"`
	Category   string            `json:"category,omitempty"`
	Language   string            `json:"language,omitempty"`
	Licence    string            `json:"licence,omitempty"`
	Sensitive  string            `json:"sensitive,omitempty"` // the creator's warning; "" = none
	NoDownload bool              `json:"no_download,omitempty"`
	Comments   string            `json:"comments,omitempty"` // policy; "" = the channel's default
	Chapters   []catalog.Chapter `json:"chapters,omitempty"` // "" = read them from the description
	Pinned     bool              `json:"pinned,omitempty"`   // mirrors are asked to keep it first
	Working    string            `json:"working,omitempty"`  // replace or trim, while the old version keeps playing
	OrigBytes  int64             `json:"orig_bytes,omitempty"`
	CutStart   float64           `json:"cut_start,omitempty"` // where the video starts in the kept original
	Source     string            `json:"source,omitempty"`    // where it was imported from
	Daily      map[string]Day    `json:"daily,omitempty"`     // by UTC day, the last 60
}

// Day is what this node served of a video in one day. Nothing about viewers is kept.
type Day struct {
	Plays int64 `json:"plays"`
	Bytes int64 `json:"bytes"`
}

// Job is one media job; the queue is persisted, so jobs survive restarts.
type Job struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"` // transcode, replace, trim or fetch
	Video    string    `json:"video"`
	State    string    `json:"state"` // queued, running, done, failed
	Attempts int       `json:"attempts"`
	Created  time.Time `json:"created"`
	Started  time.Time `json:"started,omitzero"`
	Finished time.Time `json:"finished,omitzero"`
	Error    string    `json:"error,omitempty"`
	Step     string    `json:"step,omitempty"`
	Start    float64   `json:"start,omitempty"` // trim
	End      float64   `json:"end,omitempty"`
	URL      string    `json:"url,omitempty"` // fetch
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
	Indexed   bool      `json:"indexed"`         // learned from an index peer (listed, not followed)
	Offer     bool      `json:"offer,omitempty"` // tell the creator this node keeps copies
	Node      string    `json:"node,omitempty"`  // followed because this whole node is followed
	Copies    int       `json:"copies"`          // verified videos kept here
	Skipped   int       `json:"skipped"`         // over the space cap
	Checked   time.Time `json:"checked,omitzero"`
	Closed    bool      `json:"closed,omitempty"`
	Served    int64     `json:"served,omitempty"` // bytes this node sent of its copies
}

// PeerNode is another node this one follows as a whole: every public channel it hosts, new
// ones included.
type PeerNode struct {
	URL       string    `json:"url"`
	Name      string    `json:"name"`
	Mirror    bool      `json:"mirror"`
	Skip      []string  `json:"skip,omitempty"` // channels unfollowed by hand
	LastSync  time.Time `json:"last_sync,omitzero"`
	LastError string    `json:"last_error,omitempty"`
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

	KeepOriginals   bool     `json:"keep_originals"`   // keep uploads after processing, for later edits
	UplinkMbps      float64  `json:"uplink_mbps"`      // the connection's upload speed (0 = unknown)
	TorSocks        string   `json:"tor_socks"`        // SOCKS5 port for .onion nodes ("" = find a local Tor)
	SharePeers      bool     `json:"share_peers"`      // tell visitors which nodes this one follows
	NoEmbeds        bool     `json:"no_embeds"`        // refuse other sites' embedded players
	BlockedWords    []string `json:"blocked_words"`    // held or refused in every comment and chat here
	BlockedChannels []string `json:"blocked_channels"` // never listed, fetched or served here
	Editors         []string `json:"editors"`          // my other devices that may open the Studio
	About           string   `json:"about"`            // what this node is, for visitors
	SetupDone       bool     `json:"setup_done"`       // the first-run steps were finished or skipped
}

func defaultSettings() Settings {
	return Settings{NodeName: "RayTube", ChannelQuota: 20 << 30, NodeQuota: 100 << 30, MaxUpload: 4 << 30,
		MaxRenditions: 3, JobThreads: 2, JobTimeoutMin: 120, MirrorMaxBytes: 20 << 30, RTMPListen: "127.0.0.1:1935"}
}

// State is everything RayTube keeps except media files, keys and chat logs.
type State struct {
	V           int                     `json:"v"`
	Settings    Settings                `json:"settings"`
	Channels    map[string]*Channel     `json:"channels"`
	Videos      map[string]*Video       `json:"videos"`
	Jobs        []*Job                  `json:"jobs"`
	Remotes     map[string]*Remote      `json:"remotes"`
	Seen        map[string]catalog.Seen `json:"seen"` // replay tracking of every catalog accepted
	Streams     map[string]*Stream      `json:"streams"`
	Chatters    map[string]*Chatter     `json:"chatters"`
	Egress      int64                   `json:"egress_bytes"`
	EgressDaily map[string]int64        `json:"egress_daily,omitempty"`
	Nodes       map[string]*PeerNode    `json:"nodes,omitempty"`
	Reports     []*Report               `json:"reports,omitempty"`
	// EditorSeed is the installer's --allow device that was last copied into Settings.Editors.
	EditorSeed string `json:"editor_seed,omitempty"`
}

func newState() *State {
	return &State{V: 1, Settings: defaultSettings(), Channels: map[string]*Channel{}, Videos: map[string]*Video{},
		Remotes: map[string]*Remote{}, Seen: map[string]catalog.Seen{}, Streams: map[string]*Stream{}, Chatters: map[string]*Chatter{}, Nodes: map[string]*PeerNode{}}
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
	if s.Nodes == nil {
		s.Nodes = map[string]*PeerNode{}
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

func readFileLimit(p string, limit int64) ([]byte, error) {
	if fileSize(p) > limit {
		return nil, errors.New("file too large")
	}
	return os.ReadFile(p)
}
