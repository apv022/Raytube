package raytube

import (
	"os"
	"strings"
	"time"
)

// housekeeping does the slow periodic work: saving counters, pruning, looking at followed nodes
// and indexes, and re-reading mirrored copies.
func (a *App) housekeeping() {
	defer a.wg.Done()
	var hourly, sixHourly time.Time
	first := time.NewTimer(20 * time.Second) // let the node come up first
	defer first.Stop()
	tick := time.NewTicker(2 * time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-first.C:
		case <-tick.C:
		}
		now := time.Now()
		a.mu.Lock()
		a.save() // plays and bytes since the last change
		a.mu.Unlock()
		if now.Sub(hourly) >= time.Hour {
			hourly = now
			a.refreshNodes(a.ctx)
			a.pruneChat()
			a.prunePartials()
		}
		if now.Sub(sixHourly) >= 6*time.Hour {
			sixHourly = now
			a.mu.Lock()
			peers := len(a.st.Settings.IndexPeers)
			a.mu.Unlock()
			if peers > 0 {
				if _, err := a.RefreshIndex(a.ctx); err != nil {
					a.logf("index: %v", err)
				}
			}
		}
		// One mirrored channel at a time, each about once a day.
		var due string
		a.mu.Lock()
		for id, r := range a.st.Remotes {
			if r.Mirror && r.Copies > 0 && a.now().Sub(r.Checked) > 24*time.Hour && (due == "" || r.Checked.Before(a.st.Remotes[due].Checked)) {
				due = id
			}
		}
		a.mu.Unlock()
		if due != "" {
			if bad, err := a.VerifyMirror(a.ctx, due); bad > 0 || err != nil {
				a.logf("mirror %s: %d damaged copies replaced, %v", due, bad, err)
			}
		}
	}
}

// sweepUploads removes temporary files a crash left behind. Nothing that belongs to a video or
// an unfinished upload matches.
func (a *App) sweepUploads() {
	ents, _ := os.ReadDir(a.path("upload"))
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, "import-") || strings.HasPrefix(n, "art-") || strings.HasSuffix(n, ".part") || strings.HasSuffix(n, ".thumb.in") {
			os.RemoveAll(a.path("upload", n))
		}
	}
	// Portable paths may contain brackets or other glob metacharacters. A scan
	// must only remove abandoned restores under this exact profile.
	children, _ := os.ReadDir(a.cfg.Data)
	for _, child := range children {
		if strings.HasPrefix(child.Name(), ".restore-") {
			os.RemoveAll(a.path(child.Name()))
		}
	}
}
