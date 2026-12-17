package catalog

import (
	"errors"
	"sync"
)

// ErrReplay is returned for a catalog older than, or equal to, the newest one already accepted.
var ErrReplay = errors.New("catalog: replayed or rolled back (seq not newer than the last accepted)")

// ErrEquivocation is returned for a second, different catalog with an already-accepted seq.
var ErrEquivocation = errors.New("catalog: two different catalogs with the same seq")

// Seen is the newest accepted version of a channel.
type Seen struct {
	Seq    uint64 `json:"seq"`
	Digest string `json:"digest"`
}

// Tracker remembers the newest accepted catalog per channel and refuses anything not newer.
// It is safe for concurrent use. The caller persists Snapshot.
type Tracker struct {
	mu   sync.Mutex
	seen map[string]Seen
}

// NewTracker starts from a snapshot (may be nil).
func NewTracker(s map[string]Seen) *Tracker {
	t := &Tracker{seen: map[string]Seen{}}
	for k, v := range s {
		t.seen[k] = v
	}
	return t
}

// Check reports whether c would be accepted, without recording it. An identical copy of the
// newest accepted catalog is reported as (false, nil): nothing new.
func (t *Tracker) Check(c *Catalog) (newer bool, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.check(c)
}

func (t *Tracker) check(c *Catalog) (bool, error) {
	s, ok := t.seen[c.Channel]
	if !ok || c.Seq > s.Seq {
		return true, nil
	}
	if c.Seq == s.Seq {
		if c.Digest() == s.Digest {
			return false, nil
		}
		return false, ErrEquivocation
	}
	return false, ErrReplay
}

// Accept records c if it is newer; see Check.
func (t *Tracker) Accept(c *Catalog) (bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	newer, err := t.check(c)
	if newer {
		t.seen[c.Channel] = Seen{Seq: c.Seq, Digest: c.Digest()}
	}
	return newer, err
}

// Get returns what was accepted for channel.
func (t *Tracker) Get(channel string) (Seen, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.seen[channel]
	return s, ok
}

// Forget drops a channel (unfollowed).
func (t *Tracker) Forget(channel string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.seen, channel)
}

// Snapshot returns a copy of the state for persisting.
func (t *Tracker) Snapshot() map[string]Seen {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string]Seen, len(t.seen))
	for k, v := range t.seen {
		out[k] = v
	}
	return out
}
