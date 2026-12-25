package raytube

import (
	"bufio"
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Comments under videos. Like live chat, they live only on the node that hosts the video: the
// creator owns the thread, mirrors never copy it, and nobody needs an account, only a name on
// this node (the same one as in chat). Each video's thread is an append-only log.

const (
	maxComment        = 2000
	maxVideoComments  = 20000
	commentGap        = 10 * time.Second
	commentsPerSecond = 5
)

// Comment is one entry of a thread.
type Comment struct {
	Seq    uint64    `json:"seq"`
	At     time.Time `json:"at"`
	Parent uint64    `json:"parent,omitempty"`
	Handle string    `json:"handle"`
	Role   string    `json:"role"` // viewer or creator
	Text   string    `json:"text"`
	Held   string    `json:"held,omitempty"` // why it waits for the creator; "" = published
	Pinned bool      `json:"pinned,omitempty"`
}

type commentEvent struct {
	Op  string   `json:"op"` // add, delete, approve, pin, unpin
	Seq uint64   `json:"seq,omitempty"`
	Add *Comment `json:"add,omitempty"`
}

type thread struct {
	seq   uint64
	items map[uint64]*Comment
}

type commentStore struct {
	a       *App
	mu      sync.Mutex
	threads map[string]*thread
	last    map[string]time.Time // last comment by name
	window  []time.Time
}

func newComments(a *App) *commentStore {
	return &commentStore{a: a, threads: map[string]*thread{}, last: map[string]time.Time{}}
}

func (c *commentStore) path(vid string) string { return c.a.path("comments", vid+".jsonl") }

func (t *thread) apply(e commentEvent) {
	switch e.Op {
	case "add":
		if e.Add != nil {
			t.items[e.Add.Seq] = e.Add
			t.seq = max(t.seq, e.Add.Seq)
		}
	case "delete":
		delete(t.items, e.Seq)
		for s, x := range t.items {
			if x.Parent == e.Seq {
				delete(t.items, s)
			}
		}
	case "approve":
		if x := t.items[e.Seq]; x != nil {
			x.Held = ""
		}
	case "pin", "unpin":
		for _, x := range t.items {
			x.Pinned = e.Op == "pin" && x.Seq == e.Seq
		}
	}
}

func (c *commentStore) threadLocked(vid string) *thread {
	t := c.threads[vid]
	if t != nil {
		return t
	}
	t = &thread{items: map[uint64]*Comment{}}
	if f, err := os.Open(c.path(vid)); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 16<<10), 1<<20)
		for sc.Scan() {
			var e commentEvent
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				t.apply(e)
			}
		}
		f.Close()
	}
	if len(c.threads) > 500 { // only a cache: the logs are the truth
		c.threads = map[string]*thread{}
	}
	c.threads[vid] = t
	return t
}

func (c *commentStore) appendLocked(vid string, t *thread, e commentEvent) error {
	b, _ := json.Marshal(e)
	f, err := os.OpenFile(c.path(vid), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		t.apply(e)
	}
	return err
}

func (c *commentStore) drop(vid string) {
	c.mu.Lock()
	delete(c.threads, vid)
	c.mu.Unlock()
	os.Remove(c.path(vid))
}

func (a *App) commentPolicyLocked(v *Video) string {
	if v.Comments != "" {
		return v.Comments
	}
	if ch := a.st.Channels[v.Channel]; ch != nil && ch.Comments != "" {
		return ch.Comments
	}
	return CommentsOpen
}

// commentVideo is a video of this node whose thread the public may read.
func (a *App) commentVideo(ch, vid string) (Video, string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := a.st.Videos[vid]
	if v == nil || v.Channel != ch || !a.publiclyServed(v) {
		return Video{}, "", false
	}
	return *v, a.commentPolicyLocked(v), true
}

type publicComment struct {
	Comment
	Replies []Comment `json:"replies,omitempty"`
}

// list returns published top-level comments, the pinned one first and then newest first.
func (c *commentStore) list(vid string, before uint64, limit int) (out []publicComment, total int, more bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.threadLocked(vid)
	replies := map[uint64][]Comment{}
	var top []Comment
	for _, x := range t.items {
		if x.Held != "" {
			continue
		}
		total++
		if x.Parent != 0 {
			replies[x.Parent] = append(replies[x.Parent], *x)
		} else if before == 0 || x.Seq < before && !x.Pinned {
			top = append(top, *x)
		}
	}
	sort.Slice(top, func(i, j int) bool {
		if top[i].Pinned != top[j].Pinned {
			return top[i].Pinned
		}
		return top[i].Seq > top[j].Seq
	})
	if len(top) > limit {
		top, more = top[:limit], true
	}
	for _, x := range top {
		r := replies[x.Seq]
		sort.Slice(r, func(i, j int) bool { return r[i].Seq < r[j].Seq })
		out = append(out, publicComment{Comment: x, Replies: r})
	}
	return orEmpty(out), total, more
}

func (c *commentStore) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /comments/{ch}/{vid}", c.get)
	mux.HandleFunc("POST /comments/{ch}/{vid}", c.post)
	mux.HandleFunc("POST /comments/{ch}/{vid}/report", c.report)
}

func (c *commentStore) get(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*") // a mirror's page shows the origin's thread
	v, policy, ok := c.a.commentVideo(r.PathValue("ch"), r.PathValue("vid"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	if policy == CommentsOff {
		writeJSON(w, map[string]any{"policy": policy, "comments": []any{}, "total": 0})
		return
	}
	before, _ := strconv.ParseUint(r.URL.Query().Get("before"), 10, 64)
	list, total, more := c.list(v.ID, before, 30)
	writeJSON(w, map[string]any{"policy": policy, "comments": list, "total": total, "more": more})
}

func (c *commentStore) post(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token  string `json:"token"`
		Text   string `json:"text"`
		Parent uint64 `json:"parent"`
	}
	if !readJSON(r, &in) {
		chatError(w, 400, "bad_request", "send JSON with token and text")
		return
	}
	v, policy, ok := c.a.commentVideo(r.PathValue("ch"), r.PathValue("vid"))
	if !ok {
		chatError(w, 404, "not_found", "no such video")
		return
	}
	who := c.a.chat.identify(in.Token)
	switch {
	case policy == CommentsOff:
		chatError(w, 403, "off", "comments are off for this video")
		return
	case who == nil || who.Guest:
		chatError(w, 403, "no_identity", "pick a name first")
		return
	case who.Banned || c.a.bannedFrom(v.Channel, who.Handle):
		chatError(w, 403, "banned", "you can't comment on this channel")
		return
	}
	held := ""
	if policy == CommentsHeld {
		held = "the creator approves comments first"
	}
	if linkRe.MatchString(in.Text) {
		held = "it has a link"
	}
	if c.a.blockedText(v.Channel, in.Text) {
		held = "it has a blocked word"
	}
	x, e := c.add(v, Comment{Parent: in.Parent, Handle: who.Handle, Role: "viewer", Text: in.Text, Held: held}, true)
	if e != nil {
		status := 429
		if e.code == "bad_text" || e.code == "not_found" {
			status = 400
		}
		chatError(w, status, e.code, e.msg)
		return
	}
	writeJSON(w, x)
}

// cleanComment keeps line breaks but no other control characters.
func cleanComment(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i := range lines {
		lines[i] = cleanText(lines[i])
	}
	s = strings.TrimSpace(strings.Join(lines, "\n"))
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return s
}

func (c *commentStore) add(v Video, x Comment, limited bool) (*Comment, *chatErr) {
	x.Text = cleanComment(x.Text)
	if n := utf8.RuneCountInString(x.Text); n < 1 || n > maxComment {
		return nil, &chatErr{"bad_text", "comments are 1 to 2000 characters"}
	}
	now := c.a.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.threadLocked(v.ID)
	if x.Parent != 0 {
		p := t.items[x.Parent]
		if p == nil || p.Held != "" {
			return nil, &chatErr{"not_found", "that comment is gone"}
		}
		if p.Parent != 0 {
			x.Parent = p.Parent // replies stay one level deep
		}
	}
	if limited {
		if l, ok := c.last[x.Handle]; ok && now.Sub(l) < commentGap {
			return nil, &chatErr{"slow", "wait a few seconds between comments"}
		}
		k := 0
		for _, w := range c.window {
			if now.Sub(w) < time.Second {
				c.window[k] = w
				k++
			}
		}
		if c.window = c.window[:k]; k >= commentsPerSecond {
			return nil, &chatErr{"busy", "comments are busy, try again"}
		}
		for _, o := range t.items {
			if o.Handle == x.Handle && o.Text == x.Text {
				return nil, &chatErr{"duplicate", "you already said that here"}
			}
		}
		if len(t.items) >= maxVideoComments {
			return nil, &chatErr{"full", "this video has too many comments"}
		}
	}
	x.Seq, x.At = t.seq+1, now.UTC()
	if err := c.appendLocked(v.ID, t, commentEvent{Op: "add", Add: &x}); err != nil {
		return nil, &chatErr{"error", "could not save the comment"}
	}
	if limited {
		if len(c.last) > 50000 {
			c.last = map[string]time.Time{}
		}
		c.last[x.Handle] = now
		c.window = append(c.window, now)
	}
	c.a.studioEvent("comment", map[string]any{"video": v.ID, "seq": x.Seq, "held": x.Held != ""})
	out := x
	return &out, nil
}

func (c *commentStore) report(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token  string `json:"token"`
		Seq    uint64 `json:"seq"`
		Reason string `json:"reason"`
	}
	if !readJSON(r, &in) {
		chatError(w, 400, "bad_request", "bad report")
		return
	}
	v, _, ok := c.a.commentVideo(r.PathValue("ch"), r.PathValue("vid"))
	if !ok {
		chatError(w, 404, "not_found", "no such video")
		return
	}
	who := c.a.chat.identify(in.Token)
	if who == nil || who.Banned {
		chatError(w, 403, "no_identity", "pick a name to report")
		return
	}
	c.mu.Lock()
	x := c.threadLocked(v.ID).items[in.Seq]
	var text, handle string
	if x != nil {
		text, handle = x.Text, x.Handle
	}
	c.mu.Unlock()
	if x == nil {
		chatError(w, 404, "not_found", "no such comment")
		return
	}
	c.a.addReport(Report{Kind: "comment", Channel: v.Channel, Target: v.ID, Title: v.Title, Seq: in.Seq, Handle: handle, Text: text, Reason: in.Reason, By: who.Handle})
	w.WriteHeader(204)
}

// StudioComment is a comment with the video it is under.
type StudioComment struct {
	Comment
	Video string `json:"video"`
	Title string `json:"title"`
}

// Comments lists comments for the studio, newest first; held limits it to those waiting.
func (a *App) Comments(channel, video string, held bool) []StudioComment {
	a.mu.Lock()
	vids := map[string]string{}
	for _, v := range a.st.Videos {
		if (channel == "" || v.Channel == channel) && (video == "" || v.ID == video) {
			vids[v.ID] = v.Title
		}
	}
	a.mu.Unlock()
	var out []StudioComment
	a.comments.mu.Lock()
	for id, title := range vids {
		if a.comments.threads[id] == nil && fileSize(a.comments.path(id)) == 0 {
			continue
		}
		for _, x := range a.comments.threadLocked(id).items {
			if !held || x.Held != "" {
				out = append(out, StudioComment{Comment: *x, Video: id, Title: title})
			}
		}
	}
	a.comments.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return orEmpty(out[:min(len(out), 300)])
}

// CommentReply writes under a video as its channel.
func (a *App) CommentReply(video string, parent uint64, text string) (*Comment, error) {
	a.mu.Lock()
	v := a.st.Videos[video]
	var vc Video
	handle := ""
	if v != nil {
		vc = *v
		if ch := a.st.Channels[v.Channel]; ch != nil {
			handle = ch.Handle
		}
	}
	a.mu.Unlock()
	if v == nil {
		return nil, errf("not_found", "no such video")
	}
	x, e := a.comments.add(vc, Comment{Parent: parent, Handle: handle, Role: "creator", Text: text}, false)
	if e != nil {
		return nil, errf("bad_request", "%s", e.msg)
	}
	return x, nil
}

// CommentDo deletes, approves, pins or unpins a comment.
func (a *App) CommentDo(video string, seq uint64, op string) error {
	switch op {
	case "delete", "approve", "pin", "unpin":
	default:
		return errf("bad_request", "do must be delete, approve, pin or unpin")
	}
	a.mu.Lock()
	known := a.st.Videos[video] != nil
	a.mu.Unlock()
	if !known {
		return errf("not_found", "no such video")
	}
	a.comments.mu.Lock()
	defer a.comments.mu.Unlock()
	t := a.comments.threadLocked(video)
	x := t.items[seq]
	if x == nil {
		return errf("not_found", "no such comment")
	}
	if op == "pin" && (x.Parent != 0 || x.Held != "") {
		return errf("bad_request", "only a published top-level comment can be pinned")
	}
	return a.comments.appendLocked(video, t, commentEvent{Op: op, Seq: seq})
}

// adopt takes over a thread that came with an imported channel. The names in it are reserved, so
// nobody here can register one and speak as that person.
func (c *commentStore) adopt(vid, from string) {
	b, err := os.ReadFile(from)
	if err != nil {
		return
	}
	t := &thread{items: map[uint64]*Comment{}}
	for _, ln := range strings.Split(string(b), "\n") {
		var e commentEvent
		if json.Unmarshal([]byte(ln), &e) == nil {
			t.apply(e)
		}
	}
	var out []byte
	for _, s := range slices.Sorted(maps.Keys(t.items)) {
		x := t.items[s]
		x.Text = cleanComment(clipRunes(x.Text, maxComment))
		if x.Text == "" || !chatHandleRe.MatchString(x.Handle) && x.Role != "creator" {
			continue
		}
		if x.Role != "creator" {
			x.Role = "viewer"
			if c.a.st.Chatters[x.Handle] == nil {
				c.a.st.Chatters[x.Handle] = &Chatter{Handle: x.Handle, TokenHash: "imported", Created: c.a.now().UTC()}
			}
		}
		b, _ := json.Marshal(commentEvent{Op: "add", Add: x})
		out = append(append(out, b...), '\n')
	}
	c.mu.Lock()
	delete(c.threads, vid)
	c.mu.Unlock()
	_ = writeAtomic(c.path(vid), out, 0o600)
}

func (c *commentStore) reset() {
	c.mu.Lock()
	c.threads = map[string]*thread{}
	c.mu.Unlock()
}
