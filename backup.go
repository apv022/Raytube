package raytube

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/apv022/raytube/internal/catalog"
)

// Whole-node backups: settings, channel keys, records, comments, chats, published media and kept
// originals in one file. Copies of other people's channels are left out, because they come back
// by themselves. With a passphrase the file is sealed (AES-256-GCM in 64 KB pieces under a key
// from PBKDF2-SHA-256), because a backup holds the channel keys.

const (
	backupMagic = "raytube-backup-sealed-v1\n"
	backupIter  = 600000
	sealChunk   = 64 << 10
)

var backupDirs = []string{"keys", "catalogs", "media", "art", "comments", "chat"}
var backupKeepRe = regexp.MustCompile(`^[a-z2-7]{16}\.(orig|thumb\.jpg|cap-[A-Za-z0-9-]{2,20}\.vtt)$`)
var backupNameRe = regexp.MustCompile(`^raytube-[0-9]{8}-[0-9]{6}(-sealed)?\.rtbackup$`)

type backupInfo struct {
	Type     string    `json:"type"` // "raytube.backup"
	V        int       `json:"v"`
	At       time.Time `json:"at"`
	Node     string    `json:"node"`
	Channels int       `json:"channels"`
	Videos   int       `json:"videos"`
}

// BackupFile is a backup kept in the data directory.
type BackupFile struct {
	Name   string    `json:"name"`
	Size   int64     `json:"size"`
	At     time.Time `json:"at"`
	Sealed bool      `json:"sealed"`
}

// WriteBackup writes a backup of the whole node to w.
func (a *App) WriteBackup(w io.Writer, passphrase string) error {
	var seal *sealWriter
	if passphrase != "" {
		var err error
		if seal, err = newSealWriter(w, passphrase); err != nil {
			return err
		}
		w = seal
	}
	gz, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
	tw := tarWriter{tar.NewWriter(gz), a}
	a.mu.Lock()
	a.st.Seen = a.tracker.Snapshot()
	st, err := json.Marshal(a.st)
	info := backupInfo{Type: "raytube.backup", V: 1, At: a.now().UTC(), Node: a.st.Settings.NodeName, Channels: len(a.st.Channels), Videos: len(a.st.Videos)}
	a.mu.Unlock()
	if err != nil {
		return err
	}
	ib, _ := json.Marshal(info)
	if err := tw.bytes("backup.json", ib, 0o600); err != nil {
		return err
	}
	if err := tw.bytes("state.json", st, 0o600); err != nil {
		return err
	}
	for _, d := range backupDirs {
		if err := tw.dir(d+"/", a.path(d), 0o600); err != nil {
			return err
		}
	}
	ents, _ := os.ReadDir(a.path("upload"))
	for _, e := range ents {
		if backupKeepRe.MatchString(e.Name()) {
			if err := tw.file("upload/"+e.Name(), a.path("upload", e.Name()), 0o600); err != nil {
				return err
			}
		}
	}
	for _, f := range []string{"library.json", "audit.jsonl"} {
		if err := tw.file(f, a.path(f), 0o600); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	if seal != nil {
		return seal.Close()
	}
	return nil
}

// MakeBackup writes a backup into the node's own backups directory, or to path when given.
func (a *App) MakeBackup(passphrase, path string) (*BackupFile, error) {
	if passphrase != "" && len([]rune(passphrase)) < 10 {
		return nil, errf("bad_request", "use a passphrase of 10 characters or more")
	}
	a.mu.Lock()
	need := int64(0)
	for _, v := range a.st.Videos {
		need += v.Bytes + v.OrigBytes
	}
	a.mu.Unlock()
	name := "raytube-" + a.now().Format("20060102-150405")
	if passphrase != "" {
		name += "-sealed"
	}
	name += ".rtbackup"
	if path == "" {
		if f := diskFree(a.cfg.Data); f >= 0 && f < need+diskReserve/2 {
			return nil, errf("quota", "a backup needs about %s of free disk; give a path on another disk", humanBytes(need))
		}
		if err := os.MkdirAll(a.path("backups"), 0o700); err != nil {
			return nil, err
		}
		path = a.path("backups", name)
	} else if !filepath.IsAbs(path) {
		return nil, errf("bad_request", "path must be absolute")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, errf("bad_request", "cannot create %s (it must not exist yet)", path)
	}
	err = a.WriteBackup(f, passphrase)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	return &BackupFile{Name: path, Size: fileSize(path), At: a.now().UTC(), Sealed: passphrase != ""}, nil
}

// Backups lists the ones in the backups directory, newest first.
func (a *App) Backups() []BackupFile {
	out := []BackupFile{}
	ents, _ := os.ReadDir(a.path("backups"))
	for _, e := range ents {
		if fi, err := e.Info(); err == nil && backupNameRe.MatchString(e.Name()) {
			out = append(out, BackupFile{Name: e.Name(), Size: fi.Size(), At: fi.ModTime().UTC(), Sealed: strings.Contains(e.Name(), "-sealed")})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out
}

// DeleteBackup removes one from the backups directory.
func (a *App) DeleteBackup(name string) error {
	if !backupNameRe.MatchString(name) {
		return errf("not_found", "no such backup")
	}
	if err := os.Remove(a.path("backups", name)); err != nil {
		return errf("not_found", "no such backup")
	}
	return nil
}

// Restore puts a backup into this node, which must not have channels yet. The file is unpacked
// and checked first, so a damaged one or a wrong passphrase changes nothing.
func (a *App) Restore(r io.Reader, passphrase string) (map[string]any, error) {
	a.mu.Lock()
	empty := len(a.st.Channels) == 0 && len(a.st.Videos) == 0
	a.mu.Unlock()
	if !empty {
		return nil, errf("conflict", "restore into a new, empty node; this one already has channels")
	}
	tmp, err := os.MkdirTemp(a.cfg.Data, ".restore-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	info, st, err := unpackBackup(r, passphrase, tmp, diskFree(a.cfg.Data)-diskReserve/2)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.st.Channels) != 0 || len(a.st.Videos) != 0 {
		return nil, errf("conflict", "a channel was made meanwhile")
	}
	for ch := range a.st.Remotes {
		a.dropRemoteLocked(ch)
	}
	for _, d := range append(slices.Clone(backupDirs), "upload") {
		src := filepath.Join(tmp, d)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if d == "upload" {
			ents, _ := os.ReadDir(src)
			for _, e := range ents {
				if err := os.Rename(filepath.Join(src, e.Name()), a.path("upload", e.Name())); err != nil {
					return nil, err
				}
			}
			continue
		}
		if err := os.RemoveAll(a.path(d)); err != nil {
			return nil, err
		}
		if err := os.Rename(src, a.path(d)); err != nil {
			return nil, err
		}
	}
	for _, f := range []string{"library.json", "audit.jsonl"} {
		if _, err := os.Stat(filepath.Join(tmp, f)); err == nil {
			_ = os.Rename(filepath.Join(tmp, f), a.path(f))
		}
	}
	cur := a.st.Settings
	st.Settings.PublicListen, st.Settings.Editors, st.Settings.LiveIngest = cur.PublicListen, cur.Editors, cur.LiveIngest // about this machine, not the library
	if st.Settings.PublicURL == "" || cur.PublicURL != "" {
		st.Settings.PublicURL = cur.PublicURL
	}
	// Followers may have seen newer catalogs than the backup holds. Counting on from the clock
	// puts the next one after all of them.
	now := uint64(a.now().Unix())
	for _, c := range st.Channels {
		c.Seq = max(c.Seq, now)
	}
	a.st = st
	if err := a.openLocked(); err != nil {
		return nil, err
	}
	a.comments.reset()
	a.chat.reset()
	for id := range a.st.Channels {
		if err := a.republishLocked(id); err != nil {
			return nil, err
		}
	}
	for id, r := range a.st.Remotes {
		a.startSyncLocked(id, r)
	}
	a.scheduleLocked()
	a.save()
	a.kick()
	return map[string]any{"node": info.Node, "from": info.At, "channels": len(a.st.Channels), "videos": len(a.st.Videos)}, nil
}

func unpackBackup(r io.Reader, passphrase, tmp string, limit int64) (*backupInfo, *State, error) {
	head := make([]byte, len(backupMagic))
	n, err := io.ReadFull(r, head)
	if err != nil {
		return nil, nil, errf("bad_request", "not a RayTube backup")
	}
	if string(head) == backupMagic {
		if passphrase == "" {
			return nil, nil, errf("bad_request", "this backup needs its passphrase")
		}
		if r, err = newOpenReader(r, passphrase); err != nil {
			return nil, nil, err
		}
	} else {
		r = io.MultiReader(bytes.NewReader(head[:n]), r)
	}
	gz, err := gzip.NewReader(r)
	if err != nil {
		if errors.Is(err, errSealed) {
			return nil, nil, errf("bad_request", "wrong passphrase, or the backup is damaged")
		}
		return nil, nil, errf("bad_request", "not a RayTube backup")
	}
	if err := unpack(tar.NewReader(gz), tmp, limit, func(n string) bool {
		d, rest, sub := strings.Cut(n, "/")
		if !sub {
			return slices.Contains([]string{"backup.json", "state.json", "library.json", "audit.jsonl", "audit.jsonl.old"}, n)
		}
		return slices.Contains(backupDirs, d) || d == "upload" && backupKeepRe.MatchString(rest)
	}); err != nil {
		return nil, nil, err
	}
	// The gzip trailer is only checked at the end of the stream.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return nil, nil, errf("bad_request", "the backup is damaged or incomplete")
	}
	var info backupInfo
	b, err := os.ReadFile(filepath.Join(tmp, "backup.json"))
	if err != nil || json.Unmarshal(b, &info) != nil || info.Type != "raytube.backup" {
		return nil, nil, errf("bad_request", "not a RayTube backup")
	}
	if info.V != 1 {
		return nil, nil, errf("bad_request", "this backup was made by a newer RayTube; update first")
	}
	if _, err := os.Stat(filepath.Join(tmp, "state.json")); err != nil {
		return nil, nil, errf("bad_request", "the backup has no records")
	}
	st, err := loadState(filepath.Join(tmp, "state.json"))
	if err != nil {
		return nil, nil, errf("bad_request", "the backup's records are damaged")
	}
	for id, c := range st.Channels {
		if !catalog.ValidChannelID(id) || c == nil || c.ID != id {
			return nil, nil, errf("bad_request", "the backup's records are damaged")
		}
		k, err := readKey(filepath.Join(tmp, "keys", id+".key"), id)
		if err != nil || k == nil {
			return nil, nil, errf("bad_request", "the backup is missing the key of @%s", clipRunes(c.Handle, 32))
		}
	}
	for id, v := range st.Videos {
		if !catalog.ValidVideoID(id) || v == nil || v.ID != id || st.Channels[v.Channel] == nil {
			return nil, nil, errf("bad_request", "the backup's records are damaged")
		}
		if v.ManifestSHA == "" { // it was still being processed, and its upload isn't in a backup
			if v.Source == "" {
				v.Status, v.Error = StatusFailed, "it was still being processed when the backup was made; upload it again"
			}
			continue
		}
		v.Working = ""
	}
	st.Jobs = slices.DeleteFunc(st.Jobs, func(j *Job) bool { return j == nil || (j.State != "done" && j.State != "failed" && j.Kind != "fetch") })
	// Files were unpacked private; published ones are served, so directories open up again.
	for _, d := range []string{"media", "catalogs", "art"} {
		_ = filepath.WalkDir(filepath.Join(tmp, d), func(p string, e os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if e.IsDir() {
				return os.Chmod(p, 0o755)
			}
			return os.Chmod(p, 0o644)
		})
	}
	return &info, st, nil
}

// RestoreDir restores a backup into a new data directory, for the command line.
func RestoreDir(dir string, r io.Reader, passphrase string) (map[string]any, error) {
	if ents, err := os.ReadDir(dir); err == nil && len(ents) > 0 {
		if _, err := os.Stat(filepath.Join(dir, "state.json")); err == nil {
			return nil, errors.New("the data directory already has a library; restore into a new one")
		}
	}
	a, err := New(Config{Data: dir})
	if err != nil {
		return nil, err
	}
	return a.Restore(r, passphrase)
}

// The sealed format: magic, a 16-byte salt, a 4-byte iteration count, a 7-byte nonce prefix, then
// pieces of up to 64 KB. Each nonce is the prefix, a counter and a last-piece flag, so pieces
// can't be reordered, repeated or cut off unnoticed.

var errSealed = errors.New("wrong passphrase or damaged backup")

func sealCipher(pass string, salt []byte, iter int) (cipher.AEAD, error) {
	k, err := pbkdf2.Key(sha256.New, pass, salt, iter, 32)
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func sealNonce(prefix []byte, i uint32, last bool) []byte {
	n := append(append([]byte{}, prefix...), 0, 0, 0, 0, 0)
	binary.BigEndian.PutUint32(n[7:], i)
	if last {
		n[11] = 1
	}
	return n
}

type sealWriter struct {
	w      io.Writer
	c      cipher.AEAD
	prefix []byte
	i      uint32
	buf    []byte
}

func newSealWriter(w io.Writer, pass string) (*sealWriter, error) {
	head := make([]byte, 27)
	if _, err := rand.Read(head); err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint32(head[16:], backupIter)
	c, err := sealCipher(pass, head[:16], backupIter)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(append([]byte(backupMagic), head...)); err != nil {
		return nil, err
	}
	return &sealWriter{w: w, c: c, prefix: head[20:]}, nil
}

func (s *sealWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		if len(s.buf) == sealChunk { // only flushed once more follows, so the last piece is known
			if err := s.flush(false); err != nil {
				return 0, err
			}
		}
		k := min(len(p), sealChunk-len(s.buf))
		s.buf, p = append(s.buf, p[:k]...), p[k:]
	}
	return n, nil
}

func (s *sealWriter) flush(last bool) error {
	out := s.c.Seal(nil, sealNonce(s.prefix, s.i, last), s.buf, nil)
	s.i++
	if s.i == 0 {
		return errors.New("backup too large")
	}
	s.buf = s.buf[:0]
	_, err := s.w.Write(out)
	return err
}

func (s *sealWriter) Close() error { return s.flush(true) }

type openReader struct {
	r      io.Reader
	c      cipher.AEAD
	prefix []byte
	i      uint32
	raw    []byte // read ahead
	out    []byte
	done   bool
}

func newOpenReader(r io.Reader, pass string) (*openReader, error) {
	head := make([]byte, 27)
	if _, err := io.ReadFull(r, head); err != nil {
		return nil, errf("bad_request", "the backup is incomplete")
	}
	iter := int(binary.BigEndian.Uint32(head[16:]))
	if iter < 100000 || iter > 10000000 {
		return nil, errf("bad_request", "the backup is damaged")
	}
	c, err := sealCipher(pass, head[:16], iter)
	if err != nil {
		return nil, err
	}
	return &openReader{r: r, c: c, prefix: head[20:]}, nil
}

func (o *openReader) Read(p []byte) (int, error) {
	for len(o.out) == 0 {
		if o.done {
			return 0, io.EOF
		}
		size := sealChunk + o.c.Overhead()
		buf := make([]byte, size+1-len(o.raw))
		n, err := io.ReadFull(o.r, buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return 0, err
		}
		o.raw = append(o.raw, buf[:n]...)
		piece := o.raw
		if len(piece) > size { // one byte more than a piece: this is not the last one
			piece = piece[:size]
		} else {
			o.done = true
		}
		plain, err := o.c.Open(nil, sealNonce(o.prefix, o.i, o.done), piece, nil)
		if err != nil {
			return 0, fmt.Errorf("%w", errSealed)
		}
		o.i++
		o.raw = append([]byte{}, o.raw[len(piece):]...)
		o.out = plain
	}
	n := copy(p, o.out)
	o.out = o.out[n:]
	return n, nil
}
