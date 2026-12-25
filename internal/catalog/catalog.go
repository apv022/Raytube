// Package catalog defines RayTube's signed channel catalog and per-video manifests, and checks
// them. A channel is an Ed25519 key; its ID is derived from the public key, so the ID stays the
// same when the channel moves to another node, changes handle, or gains mirrors.
//
// Invariants:
//   - A catalog is valid only if its signature verifies under the key its channel ID names.
//   - seq strictly increases per channel; a Tracker refuses replays, rollbacks and two
//     different catalogs with the same seq (equivocation).
//   - A video manifest is trusted only through the sha256 the signed catalog gives for it, and
//     each media file only through the sha256 its manifest gives.
package catalog

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/apv022/raytube/internal/canon"
)

// Version is the catalog format version.
const Version = 1

const (
	catalogDomain = "raytube-catalog-v1\n"
	idPrefix      = "rt1"
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// ChannelID returns the channel ID of a public key: "rt1" and the lowercase base32 of the key.
func ChannelID(pub ed25519.PublicKey) string {
	return idPrefix + strings.ToLower(b32.EncodeToString(pub))
}

// ParseChannelID returns the public key a channel ID names.
func ParseChannelID(id string) (ed25519.PublicKey, error) {
	rest, ok := strings.CutPrefix(id, idPrefix)
	if !ok || len(rest) != 52 {
		return nil, errors.New("catalog: not a channel id")
	}
	b, err := b32.DecodeString(strings.ToUpper(rest))
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("catalog: not a channel id")
	}
	return ed25519.PublicKey(b), nil
}

// ValidChannelID reports whether id is a well-formed channel ID.
func ValidChannelID(id string) bool { _, err := ParseChannelID(id); return err == nil }

// NewKey makes a channel key.
func NewKey() (ed25519.PrivateKey, error) {
	_, k, err := ed25519.GenerateKey(rand.Reader)
	return k, err
}

// File is one file of a video: a path relative to the video's directory and its digest.
type File struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Rendition is one HLS variant.
type Rendition struct {
	Height    int    `json:"height"`
	Width     int    `json:"width"`
	Bandwidth int    `json:"bandwidth"`
	Playlist  string `json:"playlist"`
}

// Caption is a WebVTT caption track.
type Caption struct {
	Lang  string `json:"lang"`
	Label string `json:"label"`
	Path  string `json:"path"`
}

// Storyboard is one sheet of small frames for the seek bar: frame i is at i*Interval seconds,
// in row i/Cols, column i%Cols.
type Storyboard struct {
	Path     string  `json:"path"`
	Interval float64 `json:"interval"`
	Count    int     `json:"count"`
	Cols     int     `json:"cols"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
}

// Chapter is a named start time in a video.
type Chapter struct {
	At    float64 `json:"at"`
	Title string  `json:"title"`
}

// Manifest describes the files of one video. It is stored as manifest.json beside the media
// and trusted through the digest the signed catalog gives for it.
type Manifest struct {
	Type       string      `json:"type"` // "raytube.video"
	V          int         `json:"v"`
	Channel    string      `json:"channel"`
	Video      string      `json:"video"`
	Duration   float64     `json:"duration"`
	Width      int         `json:"width"`
	Height     int         `json:"height"`
	Master     string      `json:"master"`
	MP4        string      `json:"mp4,omitempty"`
	Thumbnail  string      `json:"thumbnail,omitempty"`
	Renditions []Rendition `json:"renditions"`
	Captions   []Caption   `json:"captions,omitempty"`
	Storyboard *Storyboard `json:"storyboard,omitempty"`
	Files      []File      `json:"files"`
}

// Entry is one published video in a catalog.
type Entry struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	Published   time.Time `json:"published"`
	Duration    float64   `json:"duration"`
	Kind        string    `json:"kind"` // "vod" or "replay"
	Manifest    File      `json:"manifest"`
	Thumbnail   string    `json:"thumbnail,omitempty"`
	Captions    []string  `json:"captions,omitempty"` // languages, for search and listing
	Bytes       int64     `json:"bytes"`              // sum of the video's files, for mirror policies

	// Added after v0.1. They are left out when empty, so a catalog that uses none of them is
	// byte for byte what v0.1 signed; v0.1 followers refuse a catalog that does use them.
	Tags       []string  `json:"tags,omitempty"`
	Category   string    `json:"category,omitempty"`
	Language   string    `json:"language,omitempty"`
	Licence    string    `json:"licence,omitempty"`
	Sensitive  string    `json:"sensitive,omitempty"` // the creator's warning; "" means none
	Chapters   []Chapter `json:"chapters,omitempty"`
	Height     int       `json:"height,omitempty"`
	NoDownload bool      `json:"no_download,omitempty"`
	NoComments bool      `json:"no_comments,omitempty"`
}

// Playlist is a creator's ordered list of the channel's own videos.
type Playlist struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Videos      []string `json:"videos"`
}

// Link is a labelled web address on a channel page.
type Link struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// Live is a public livestream the channel announces (chat and media are origin-only).
type Live struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	State     string     `json:"state"` // scheduled, live, ended
	Scheduled *time.Time `json:"scheduled,omitempty"`
}

// Withdrawn names a video the creator removed. Mirrors and indexes must drop it.
type Withdrawn struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
}

// Profile is the channel's public face. It is RayTube-scoped: never a Sol People record.
type Profile struct {
	Handle      string `json:"handle"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Support     string `json:"support,omitempty"` // how viewers can support the creator, plain text
	Links       []Link `json:"links,omitempty"`
	Avatar      *File  `json:"avatar,omitempty"` // served at /c/{channel}/art/avatar.jpg
	Banner      *File  `json:"banner,omitempty"` // served at /c/{channel}/art/banner.jpg
}

// Catalog is a channel's signed, versioned list of public videos.
type Catalog struct {
	Type      string      `json:"type"` // "raytube.catalog"
	V         int         `json:"v"`
	Channel   string      `json:"channel"`
	Seq       uint64      `json:"seq"`
	Issued    time.Time   `json:"issued"`
	Profile   Profile     `json:"profile"`
	Endpoints []string    `json:"endpoints"`
	Index     bool        `json:"index"` // opted in to index federation
	Videos    []Entry     `json:"videos"`
	Live      []Live      `json:"live"`
	Withdrawn []Withdrawn `json:"withdrawn"`
	Pins      []string    `json:"pins"` // videos the creator asks mirrors to keep
	Playlists []Playlist  `json:"playlists,omitempty"`
	Closed    bool        `json:"closed,omitempty"` // the creator closed the channel: a final catalog
	Sig       string      `json:"sig,omitempty"`
}

func (c *Catalog) signingBytes() ([]byte, error) {
	cp := *c
	cp.Sig = ""
	b, err := canon.Marshal(cp)
	if err != nil {
		return nil, err
	}
	return append([]byte(catalogDomain), b...), nil
}

// Sign fills Type, V, Channel and Sig using key.
func (c *Catalog) Sign(key ed25519.PrivateKey) error {
	c.Type, c.V = "raytube.catalog", Version
	c.Channel = ChannelID(key.Public().(ed25519.PublicKey))
	normalize(c)
	msg, err := c.signingBytes()
	if err != nil {
		return err
	}
	c.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(key, msg))
	return nil
}

func normalize(c *Catalog) {
	if c.Endpoints == nil {
		c.Endpoints = []string{}
	}
	if c.Videos == nil {
		c.Videos = []Entry{}
	}
	if c.Live == nil {
		c.Live = []Live{}
	}
	if c.Withdrawn == nil {
		c.Withdrawn = []Withdrawn{}
	}
	if c.Pins == nil {
		c.Pins = []string{}
	}
}

// Limits on what a verifier accepts, so a hostile catalog can't exhaust memory.
const (
	MaxCatalogBytes  = 4 << 20
	MaxManifestBytes = 8 << 20
	MaxVideos        = 20000
	MaxFiles         = 50000

	MaxPlaylists      = 500
	MaxPlaylistVideos = 1000
	MaxArtBytes       = 2 << 20
)

var (
	videoIDRe = regexp.MustCompile(`^[a-z2-7]{16}$`)
	handleRe  = regexp.MustCompile(`^[a-z0-9_]{2,32}$`)
	hexRe     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ValidVideoID reports whether id is a well-formed video or stream ID.
func ValidVideoID(id string) bool { return videoIDRe.MatchString(id) }

// ValidHandle reports whether h is a well-formed node-scoped handle.
func ValidHandle(h string) bool { return handleRe.MatchString(h) }

// NewVideoID returns a random 80-bit ID in lowercase base32 (16 characters).
func NewVideoID() string {
	var b [10]byte
	_, _ = rand.Read(b[:])
	return strings.ToLower(b32.EncodeToString(b[:]))
}

// Parse decodes and verifies a catalog. now bounds how far in the future Issued may be.
func Parse(raw []byte, now time.Time) (*Catalog, error) {
	if len(raw) > MaxCatalogBytes {
		return nil, errors.New("catalog: too large")
	}
	// The signature covers the document as received, fields this version doesn't know included,
	// so a newer node can add fields without older followers refusing its catalogs.
	msg, err := rawSigningBytes(raw)
	if err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	var c Catalog
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	normalize(&c)
	if err := c.verify(msg, now); err != nil {
		return nil, err
	}
	return &c, nil
}

func rawSigningBytes(raw []byte) ([]byte, error) {
	b, err := canon.JSON(raw) // refuses duplicate keys and trailing data
	if err != nil {
		return nil, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	delete(m, "sig")
	for k := range m {
		// encoding/json matches keys in any letter case, so a second spelling of a known key
		// could mean something else to another reader.
		if k != strings.ToLower(k) {
			return nil, fmt.Errorf("unexpected key %q", k)
		}
	}
	if b, err = canon.Marshal(m); err != nil {
		return nil, err
	}
	return append([]byte(catalogDomain), b...), nil
}

// Verify checks the signature and the shape of c.
func (c *Catalog) Verify(now time.Time) error {
	normalize(c)
	msg, err := c.signingBytes()
	if err != nil {
		return err
	}
	return c.verify(msg, now)
}

func (c *Catalog) verify(msg []byte, now time.Time) error {
	if c.Type != "raytube.catalog" || c.V != Version {
		return errors.New("catalog: unknown type or version")
	}
	pub, err := ParseChannelID(c.Channel)
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(c.Sig)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("catalog: bad signature encoding")
	}
	if !ed25519.Verify(pub, msg, sig) {
		return errors.New("catalog: signature does not verify")
	}
	if c.Seq == 0 {
		return errors.New("catalog: seq must be at least 1")
	}
	if !now.IsZero() && c.Issued.After(now.Add(10*time.Minute)) {
		return errors.New("catalog: issued in the future")
	}
	if !ValidHandle(c.Profile.Handle) {
		return errors.New("catalog: bad handle")
	}
	if len(c.Videos) > MaxVideos {
		return errors.New("catalog: too many videos")
	}
	seen := map[string]bool{}
	for _, v := range c.Videos {
		if !ValidVideoID(v.ID) || seen[v.ID] {
			return errors.New("catalog: bad or repeated video id")
		}
		seen[v.ID] = true
		if v.Manifest.Path != "manifest.json" || !hexRe.MatchString(v.Manifest.SHA256) {
			return errors.New("catalog: bad manifest reference")
		}
	}
	for _, w := range c.Withdrawn {
		if !ValidVideoID(w.ID) || seen[w.ID] {
			return errors.New("catalog: a withdrawn video is still listed")
		}
	}
	for _, e := range c.Endpoints {
		if !strings.HasPrefix(e, "http://") && !strings.HasPrefix(e, "https://") {
			return errors.New("catalog: endpoint is not an http(s) URL")
		}
	}
	for _, l := range c.Profile.Links {
		if !strings.HasPrefix(l.URL, "http://") && !strings.HasPrefix(l.URL, "https://") {
			return errors.New("catalog: channel link is not an http(s) URL")
		}
	}
	for _, f := range []*File{c.Profile.Avatar, c.Profile.Banner} {
		if f != nil && (!hexRe.MatchString(f.SHA256) || f.Size < 0 || f.Size > MaxArtBytes) {
			return errors.New("catalog: bad channel picture")
		}
	}
	if len(c.Playlists) > MaxPlaylists {
		return errors.New("catalog: too many playlists")
	}
	lists := map[string]bool{}
	for _, p := range c.Playlists {
		if !ValidVideoID(p.ID) || lists[p.ID] || len(p.Videos) > MaxPlaylistVideos {
			return errors.New("catalog: bad playlist")
		}
		lists[p.ID] = true
		for _, id := range p.Videos {
			if !ValidVideoID(id) {
				return errors.New("catalog: bad playlist entry")
			}
		}
	}
	return nil
}

// Video returns the entry for id.
func (c *Catalog) Video(id string) (Entry, bool) {
	for _, v := range c.Videos {
		if v.ID == id {
			return v, true
		}
	}
	return Entry{}, false
}

// Digest is the sha256 hex of the catalog's canonical signed form, naming this exact version.
func (c *Catalog) Digest() string {
	b, _ := canon.Marshal(c)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// SafePath reports whether p is a clean relative path inside a video directory.
func SafePath(p string) bool {
	if p == "" || len(p) > 200 || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
		return false
	}
	if path.Clean(p) != p || strings.HasPrefix(p, "..") || strings.Contains(p, "/../") {
		return false
	}
	for _, r := range p {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '/' || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// ParseManifest decodes a manifest whose bytes must hash to want, for channel and video.
func ParseManifest(raw []byte, want, channel, video string) (*Manifest, error) {
	if len(raw) > MaxManifestBytes {
		return nil, errors.New("manifest: too large")
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != want {
		return nil, errors.New("manifest: digest does not match the signed catalog")
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	if m.Type != "raytube.video" || m.Channel != channel || m.Video != video {
		return nil, errors.New("manifest: names another video")
	}
	if len(m.Files) > MaxFiles {
		return nil, errors.New("manifest: too many files")
	}
	have := map[string]bool{}
	for _, f := range m.Files {
		if !SafePath(f.Path) || !hexRe.MatchString(f.SHA256) || f.Size < 0 || have[f.Path] || f.Path == "manifest.json" {
			return nil, fmt.Errorf("manifest: bad file %q", f.Path)
		}
		have[f.Path] = true
	}
	if m.Storyboard != nil {
		s := m.Storyboard
		if s.Interval <= 0 || s.Count < 1 || s.Count > 1000 || s.Cols < 1 || s.Cols > 100 || s.Width < 1 || s.Width > 1000 || s.Height < 1 || s.Height > 2000 {
			return nil, errors.New("manifest: bad storyboard")
		}
	}
	for _, p := range append([]string{m.Master, m.MP4, m.Thumbnail}, paths(m)...) {
		if p != "" && !have[p] {
			return nil, fmt.Errorf("manifest: %q is not among its files", p)
		}
	}
	return &m, nil
}

func paths(m Manifest) []string {
	var out []string
	for _, r := range m.Renditions {
		out = append(out, r.Playlist)
	}
	for _, c := range m.Captions {
		out = append(out, c.Path)
	}
	if m.Storyboard != nil {
		out = append(out, m.Storyboard.Path)
	}
	return out
}

// FileMap indexes a manifest's files by path.
func (m *Manifest) FileMap() map[string]File {
	out := make(map[string]File, len(m.Files))
	for _, f := range m.Files {
		out[f.Path] = f
	}
	return out
}
