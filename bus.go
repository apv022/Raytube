package raytube

import (
	"fmt"
	"net/http"
	"sync"
	"time"
)

// broker fans events out to server-sent-event subscribers by topic. A subscriber that falls
// behind is dropped (its stream ends and the client reconnects with Last-Event-ID).
type broker struct {
	mu   sync.Mutex
	subs map[string]map[chan event]struct{}
}

type event struct {
	ID   string
	Type string
	Data []byte
}

func newBroker() *broker { return &broker{subs: map[string]map[chan event]struct{}{}} }

func (b *broker) subscribe(topic string) (chan event, func()) {
	ch := make(chan event, 64)
	b.mu.Lock()
	if b.subs[topic] == nil {
		b.subs[topic] = map[chan event]struct{}{}
	}
	b.subs[topic][ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		if _, ok := b.subs[topic][ch]; ok {
			delete(b.subs[topic], ch)
			close(ch)
		}
		b.mu.Unlock()
	}
}

func (b *broker) publish(topic string, ev event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs[topic] {
		select {
		case ch <- ev:
		default:
			delete(b.subs[topic], ch)
			close(ch)
		}
	}
}

func (b *broker) count(topic string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs[topic])
}

// sse streams topic to w, first sending backlog (events after the client's Last-Event-ID).
func (b *broker) sse(w http.ResponseWriter, r *http.Request, topic string, backlog func(lastID string) []event) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", 500)
		return
	}
	ch, cancel := b.subscribe(topic)
	defer cancel()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	fmt.Fprint(w, "retry: 2000\n\n")
	last := r.Header.Get("Last-Event-ID")
	if last == "" {
		last = r.URL.Query().Get("last")
	}
	if backlog != nil {
		for _, ev := range backlog(last) {
			writeEvent(w, ev)
		}
	}
	fl.Flush()
	tick := time.NewTicker(25 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			writeEvent(w, ev)
			fl.Flush()
		case <-tick.C:
			fmt.Fprint(w, ": keepalive\n\n")
			fl.Flush()
		}
	}
}

func writeEvent(w http.ResponseWriter, ev event) {
	if ev.ID != "" {
		fmt.Fprintf(w, "id: %s\n", ev.ID)
	}
	if ev.Type != "" {
		fmt.Fprintf(w, "event: %s\n", ev.Type)
	}
	fmt.Fprintf(w, "data: %s\n\n", ev.Data)
}
