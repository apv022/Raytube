package raytube

import (
	"bufio"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/bits"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Chat modes. Writing is off unless the creator picks a writing mode; guest is the only
// anonymous one, and only when the operator allows it.
const (
	ChatOff        = "off"
	ChatReadOnly   = "read_only"  // spectators read; only the creator and moderators write
	ChatRegistered = "registered" // anyone with a chat handle on this node
	ChatApproved   = "approved"   // only handles the creator approved (subscriber mode)
	ChatGuest      = "guest"      // also guests, without a handle (operator must allow)
)

// ChatConfig is a stream's chat settings.
type ChatConfig struct {
	Mode          string               `json:"mode"`
	SlowSeconds   int                  `json:"slow_seconds"`
	RetentionDays int                  `json:"retention_days"`
	Approved      []string             `json:"approved,omitempty"`
	Muted         map[string]time.Time `json:"muted,omitempty"`
}

func (c ChatConfig) public() map[string]any {
	return map[string]any{"mode": c.Mode, "slow_seconds": c.SlowSeconds}
}

func (a *App) checkChat(c *ChatConfig) error {
	if c.Mode == "" {
		c.Mode = ChatRegistered
	}
	switch c.Mode {
	case ChatOff, ChatReadOnly, ChatRegistered, ChatApproved:
	case ChatGuest:
		a.mu.Lock()
		ok := a.st.Settings.GuestChat
		a.mu.Unlock()
		if !ok {
			return errf("forbidden", "guest chat is off on this node (operator setting)")
		}
	default:
		return errf("bad_request", "chat mode must be off, read_only, registered, approved or guest")
	}
	if c.SlowSeconds < 0 || c.SlowSeconds > 600 {
		return errf("bad_request", "slow mode is 0 to 600 seconds")
	}
	if c.RetentionDays <= 0 {
		c.RetentionDays = 30
	}
	if c.RetentionDays > 3650 {
		return errf("bad_request", "retention is at most 3650 days")
	}
	return nil
}

// Chatter is a node-scoped chat identity: a handle and a token hash. It is not a Sol identity
// and is never published beyond this node's chat.
type Chatter struct {
	Handle    string    `json:"handle"`
	TokenHash string    `json:"token_hash"`
	Guest     bool      `json:"guest"`
	Created   time.Time `json:"created"`
	Banned    bool      `json:"banned"` // node-wide, by the operator or a creator
}

// ChatMessage is one line of a room's log; a delete record hides an earlier message.
type ChatMessage struct {
	Seq     uint64    `json:"seq"`
	At      time.Time `json:"at"`
	Handle  string    `json:"handle,omitempty"`
	Role    string    `json:"role,omitempty"` // viewer, guest, creator, moderator
	Text    string    `json:"text,omitempty"`
	Deletes uint64    `json:"deletes,omitempty"`
	By      string    `json:"by,omitempty"`
}

type room struct {
	seq      uint64
	recent   []ChatMessage // last 300, deletes applied
	lastPost map[string]time.Time
	lastText map[string]string
	window   []time.Time // room-wide rate
	loaded   bool
}

type chatRooms struct {
	a      *App
	mu     sync.Mutex
	rooms  map[string]*room
	secret []byte
}

func newChatRooms(a *App) *chatRooms {
	return &chatRooms{a: a, rooms: map[string]*room{}, secret: []byte(randHex(32))}
}

func (c *chatRooms) logPath(sid string) string { return c.a.path("chat", sid+".jsonl") }

// roomLocked loads a room's recent history from its log on first use.
func (c *chatRooms) roomLocked(sid string) *room {
	r := c.rooms[sid]
	if r == nil {
		r = &room{lastPost: map[string]time.Time{}, lastText: map[string]string{}}
		c.rooms[sid] = r
	}
	if !r.loaded {
		r.loaded = true
		if f, err := os.Open(c.logPath(sid)); err == nil {
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 8192), 1<<20)
			for sc.Scan() {
				var m ChatMessage
				if json.Unmarshal(sc.Bytes(), &m) == nil {
					r.apply(m)
				}
			}
			f.Close()
		}
	}
	return r
}

func (r *room) apply(m ChatMessage) {
	if m.Seq > r.seq {
		r.seq = m.Seq
	}
	if m.Deletes != 0 {
		for i := range r.recent {
			if r.recent[i].Seq == m.Deletes {
				r.recent = append(r.recent[:i], r.recent[i+1:]...)
				break
			}
		}
		return
	}
	r.recent = append(r.recent, m)
	if len(r.recent) > 300 {
		r.recent = r.recent[len(r.recent)-300:]
	}
}

func (c *chatRooms) appendLocked(sid string, r *room, m ChatMessage) error {
	r.seq++
	m.Seq = r.seq
	m.At = c.a.now().UTC()
	b, _ := json.Marshal(m)
	f, err := os.OpenFile(c.logPath(sid), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	f.Close()
	if err != nil {
		return err
	}
	r.apply(m)
	typ := "message"
	if m.Deletes != 0 {
		typ = "delete"
	}
	c.a.bus.publish("live:"+sid, event{ID: strconv.FormatUint(m.Seq, 10), Type: typ, Data: b})
	return nil
}

func (c *chatRooms) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /chat/{ch}/{sid}/events", c.events)
	mux.HandleFunc("POST /chat/{ch}/{sid}/messages", c.post)
	mux.HandleFunc("POST /chat/{ch}/{sid}/report", c.report)
	mux.HandleFunc("GET /chat/challenge", c.challenge)
	mux.HandleFunc("POST /chat/register", c.register)
}

// events streams a stream's state changes and its chat (history first, or what came after
// the client's Last-Event-ID). Reading needs no identity.
func (c *chatRooms) events(w http.ResponseWriter, r *http.Request) {
	s, ok := c.a.publicStream(r.PathValue("ch"), r.PathValue("sid"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	c.a.bus.sse(w, r, "live:"+s.ID, func(last string) []event {
		st, _ := json.Marshal(map[string]any{"id": s.ID, "state": s.State, "title": s.Title, "chat": s.Chat.public()})
		out := []event{{Type: "state", Data: st}}
		if s.Chat.Mode == ChatOff {
			return out
		}
		after, _ := strconv.ParseUint(last, 10, 64)
		c.mu.Lock()
		rm := c.roomLocked(s.ID)
		msgs := append([]ChatMessage{}, rm.recent...)
		c.mu.Unlock()
		if after == 0 && len(msgs) > 100 {
			msgs = msgs[len(msgs)-100:]
		}
		for _, m := range msgs {
			if m.Seq > after {
				b, _ := json.Marshal(m)
				out = append(out, event{ID: strconv.FormatUint(m.Seq, 10), Type: "message", Data: b})
			}
		}
		return out
	})
}

// chatError answers with a JSON error the page shows.
func chatError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "message": msg})
}

func readJSON(r *http.Request, v any) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return false
	}
	return json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(v) == nil
}

func (c *chatRooms) identify(token string) *Chatter {
	if len(token) < 20 || len(token) > 100 {
		return nil
	}
	h := hashKey(token)
	c.a.mu.Lock()
	defer c.a.mu.Unlock()
	for _, ch := range c.a.st.Chatters {
		if hmac.Equal([]byte(ch.TokenHash), []byte(h)) {
			cc := *ch
			return &cc
		}
	}
	return nil
}

var linkRe = regexp.MustCompile(`(?i)(https?://|www\.|\.onion\b)`)

// cleanText trims a message and drops control and bidi-override characters.
func cleanText(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return ' '
		case unicode.IsControl(r), r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

func (c *chatRooms) post(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
		Text  string `json:"text"`
	}
	if !readJSON(r, &in) {
		chatError(w, 400, "bad_request", "send JSON with token and text")
		return
	}
	s, ok := c.a.publicStream(r.PathValue("ch"), r.PathValue("sid"))
	if !ok {
		chatError(w, 404, "not_found", "no such stream")
		return
	}
	who := c.identify(in.Token)
	text := cleanText(in.Text)
	code, msg := c.allowed(s, who, text)
	if code != "" {
		chatError(w, 403, code, msg)
		return
	}
	role := "viewer"
	if who.Guest {
		role = "guest"
	}
	if err := c.write(s, who.Handle, role, text, !who.Guest); err != nil {
		chatError(w, 429, err.code, err.msg)
		return
	}
	w.WriteHeader(204)
}

type chatErr struct{ code, msg string }

// allowed decides whether who may post text in s.
func (c *chatRooms) allowed(s *Stream, who *Chatter, text string) (string, string) {
	switch {
	case s.Chat.Mode == ChatOff:
		return "chat_off", "chat is off for this stream"
	case s.Chat.Mode == ChatReadOnly:
		return "read_only", "this chat is read-only"
	case who == nil:
		return "no_identity", "pick a chat name first"
	case who.Banned:
		return "banned", "you can't chat on this node"
	case who.Guest && s.Chat.Mode != ChatGuest:
		return "no_identity", "this chat needs a chat name"
	case text == "" || utf8.RuneCountInString(text) > 300:
		return "bad_text", "messages are 1 to 300 characters"
	}
	if s.Chat.Mode == ChatApproved {
		ok := false
		for _, h := range s.Chat.Approved {
			ok = ok || h == who.Handle
		}
		if !ok {
			return "not_approved", "only approved chat names can write here"
		}
	}
	if until, ok := s.Chat.Muted[who.Handle]; ok && until.After(c.a.now()) {
		return "muted", "you are muted until " + until.Format("15:04 MST")
	}
	c.a.mu.Lock()
	banned := false
	if ch := c.a.st.Channels[s.Channel]; ch != nil {
		for _, b := range ch.ChatBans {
			banned = banned || b == who.Handle
		}
	}
	c.a.mu.Unlock()
	if banned {
		return "banned", "you are banned from this channel's chat"
	}
	if c.a.blockedText(s.Channel, text) {
		return "blocked_word", "that message has a word this chat doesn't allow"
	}
	if linkRe.MatchString(text) && c.a.now().Sub(who.Created) < 10*time.Minute {
		return "links", "new chat names can't post links for 10 minutes"
	}
	return "", ""
}

// write appends a message with slow mode, duplicate and room-rate limits.
func (c *chatRooms) write(s *Stream, handle, role, text string, limited bool) *chatErr {
	c.mu.Lock()
	defer c.mu.Unlock()
	rm := c.roomLocked(s.ID)
	now := c.a.now()
	if limited || role == "guest" {
		gap := time.Duration(max(s.Chat.SlowSeconds, 1)) * time.Second
		if role == "guest" {
			gap = max(gap, 5*time.Second)
		}
		if t, ok := rm.lastPost[handle]; ok && now.Sub(t) < gap {
			return &chatErr{"slow", "slow mode: wait " + strconv.Itoa(int((gap-now.Sub(t)).Seconds())+1) + " s"}
		}
		if rm.lastText[handle] == strings.ToLower(text) && now.Sub(rm.lastPost[handle]) < 30*time.Second {
			return &chatErr{"duplicate", "you just sent that"}
		}
		// Room-wide: at most 20 messages a second.
		cut := now.Add(-time.Second)
		k := 0
		for _, t := range rm.window {
			if t.After(cut) {
				rm.window[k] = t
				k++
			}
		}
		rm.window = rm.window[:k]
		if len(rm.window) >= 20 {
			return &chatErr{"busy", "chat is busy, try again"}
		}
	}
	rm.window = append(rm.window, now)
	rm.lastPost[handle] = now
	rm.lastText[handle] = strings.ToLower(text)
	if err := c.appendLocked(s.ID, rm, ChatMessage{Handle: handle, Role: role, Text: text}); err != nil {
		return &chatErr{"error", "could not save the message"}
	}
	return nil
}

func (c *chatRooms) report(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token  string `json:"token"`
		Seq    uint64 `json:"seq"`
		Reason string `json:"reason"`
	}
	if !readJSON(r, &in) {
		chatError(w, 400, "bad_request", "bad report")
		return
	}
	s, ok := c.a.publicStream(r.PathValue("ch"), r.PathValue("sid"))
	if !ok {
		chatError(w, 404, "not_found", "no such stream")
		return
	}
	who := c.identify(in.Token)
	if who == nil || who.Banned {
		chatError(w, 403, "no_identity", "pick a chat name to report")
		return
	}
	c.mu.Lock()
	rm := c.roomLocked(s.ID)
	var found ChatMessage
	for _, m := range rm.recent {
		if m.Seq == in.Seq {
			found = m
		}
	}
	c.mu.Unlock()
	if found.Seq == 0 {
		chatError(w, 404, "not_found", "no such message")
		return
	}
	c.a.addReport(Report{Kind: "chat", Channel: s.Channel, Target: s.ID, Title: s.Title, Stream: s.ID, Seq: found.Seq,
		Handle: found.Handle, Text: found.Text, Reason: in.Reason, By: who.Handle})
	w.WriteHeader(204)
}

// powBits is the proof of work a new chat name costs (about a second in a browser): it slows
// mass registration without accounts, email or captchas.
var powBits = 18

func (c *chatRooms) challenge(w http.ResponseWriter, r *http.Request) {
	ts := strconv.FormatInt(c.a.now().Unix(), 10)
	nonce := randHex(8)
	mac := hmac.New(sha256.New, c.secret)
	mac.Write([]byte(ts + "." + nonce))
	ch := ts + "." + nonce + "." + hex.EncodeToString(mac.Sum(nil))[:32]
	writeJSON(w, map[string]any{"challenge": ch, "bits": powBits})
}

func (c *chatRooms) checkPoW(challenge, solution string) bool {
	parts := strings.Split(challenge, ".")
	if len(parts) != 3 || len(solution) > 32 {
		return false
	}
	mac := hmac.New(sha256.New, c.secret)
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))[:32]), []byte(parts[2])) {
		return false
	}
	ts, _ := strconv.ParseInt(parts[0], 10, 64)
	if age := c.a.now().Unix() - ts; age < 0 || age > 600 {
		return false
	}
	sum := sha256.Sum256([]byte(challenge + ":" + solution))
	lead := bits.LeadingZeros64(binary.BigEndian.Uint64(sum[:8]))
	return lead >= powBits
}

var chatHandleRe = regexp.MustCompile(`^[a-z0-9_]{3,24}$`)

// register makes a chat identity after a proof of work: a handle (or a guest), and a token
// the browser keeps. Handles are node-scoped; there is no global registry.
func (c *chatRooms) register(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Handle    string `json:"handle"`
		Guest     bool   `json:"guest"`
		Challenge string `json:"challenge"`
		Solution  string `json:"solution"`
	}
	if !readJSON(r, &in) {
		chatError(w, 400, "bad_request", "bad registration")
		return
	}
	if !c.checkPoW(in.Challenge, in.Solution) {
		chatError(w, 400, "pow", "proof of work failed; try again")
		return
	}
	c.a.mu.Lock()
	defer c.a.mu.Unlock()
	if used, ok := c.usedChallenges(in.Challenge); ok && used {
		chatError(w, 400, "pow", "challenge already used")
		return
	}
	handle := strings.ToLower(strings.TrimSpace(in.Handle))
	if in.Guest {
		if !c.a.st.Settings.GuestChat {
			chatError(w, 403, "forbidden", "guest chat is off on this node")
			return
		}
		handle = "guest_" + randHex(3)
	} else if !chatHandleRe.MatchString(handle) || strings.HasPrefix(handle, "guest_") {
		chatError(w, 400, "bad_handle", "a chat name is 3 to 24 lowercase letters, digits or _")
		return
	}
	if _, taken := c.a.st.Chatters[handle]; taken {
		chatError(w, 409, "taken", "that chat name is taken on this node")
		return
	}
	for _, ch := range c.a.st.Channels {
		if ch.Handle == handle {
			chatError(w, 409, "taken", "that name belongs to a channel here")
			return
		}
	}
	if len(c.a.st.Chatters) > 200000 {
		chatError(w, 503, "full", "this node has too many chat names")
		return
	}
	tok := randHex(24)
	c.a.st.Chatters[handle] = &Chatter{Handle: handle, TokenHash: hashKey(tok), Guest: in.Guest, Created: c.a.now().UTC()}
	c.a.save()
	writeJSON(w, map[string]string{"handle": handle, "token": tok})
}

var spent = struct {
	sync.Mutex
	m map[string]time.Time
}{m: map[string]time.Time{}}

// usedChallenges marks a challenge spent (each solves one registration).
func (c *chatRooms) usedChallenges(ch string) (bool, bool) {
	spent.Lock()
	defer spent.Unlock()
	now := time.Now()
	for k, t := range spent.m {
		if now.Sub(t) > 15*time.Minute {
			delete(spent.m, k)
		}
	}
	if _, ok := spent.m[ch]; ok {
		return true, true
	}
	spent.m[ch] = now
	return false, true
}

// configChanged tells viewers a stream's chat settings changed.
func (c *chatRooms) configChanged(s *Stream) {
	b, _ := json.Marshal(map[string]any{"id": s.ID, "state": s.State, "title": s.Title, "chat": s.Chat.public()})
	c.a.bus.publish("live:"+s.ID, event{Type: "state", Data: b})
}

func (c *chatRooms) drop(sid string) {
	c.mu.Lock()
	delete(c.rooms, sid)
	c.mu.Unlock()
	os.Remove(c.logPath(sid))
}

// Moderation and creator actions (studio only).

// ChatSend posts as the creator (or a moderator).
func (a *App) ChatSend(sid, role, text string) error {
	a.mu.Lock()
	s := a.st.Streams[sid]
	var sc Stream
	var handle string
	if s != nil {
		sc = *s
		if ch := a.st.Channels[s.Channel]; ch != nil {
			handle = ch.Handle
		}
	}
	a.mu.Unlock()
	if s == nil {
		return errf("not_found", "no such stream")
	}
	if sc.Chat.Mode == ChatOff {
		return errf("conflict", "chat is off for this stream")
	}
	text = cleanText(text)
	if text == "" || utf8.RuneCountInString(text) > 300 {
		return errf("bad_request", "messages are 1 to 300 characters")
	}
	if e := a.chat.write(&sc, handle, role, text, false); e != nil {
		return errf(e.code, "%s", e.msg)
	}
	return nil
}

// ChatDelete hides a message for everyone.
func (a *App) ChatDelete(sid string, seq uint64, by string) error {
	a.chat.mu.Lock()
	defer a.chat.mu.Unlock()
	rm := a.chat.roomLocked(sid)
	for _, m := range rm.recent {
		if m.Seq == seq {
			return a.chat.appendLocked(sid, rm, ChatMessage{Deletes: seq, By: by})
		}
	}
	return errf("not_found", "no such message")
}

// ChatMute stops a handle writing in one stream for minutes (0 unmutes).
func (a *App) ChatMute(sid, handle string, minutes int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.st.Streams[sid]
	if s == nil {
		return errf("not_found", "no such stream")
	}
	if s.Chat.Muted == nil {
		s.Chat.Muted = map[string]time.Time{}
	}
	if minutes <= 0 {
		delete(s.Chat.Muted, handle)
	} else {
		s.Chat.Muted[handle] = a.now().Add(time.Duration(min(minutes, 60*24*30)) * time.Minute)
	}
	a.save()
	return nil
}

// ChatBan bans (or unbans) a handle from all of a channel's chats.
func (a *App) ChatBan(channel, handle string, ban bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.st.Channels[channel]
	if c == nil {
		return errf("not_found", "no such channel")
	}
	var keep []string
	for _, h := range c.ChatBans {
		if h != handle {
			keep = append(keep, h)
		}
	}
	if ban {
		keep = append(keep, handle)
	}
	c.ChatBans = keep
	a.save()
	return nil
}

// ChatApprove adds or removes a handle from a stream's approved list.
func (a *App) ChatApprove(sid, handle string, ok bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.st.Streams[sid]
	if s == nil {
		return errf("not_found", "no such stream")
	}
	var keep []string
	for _, h := range s.Chat.Approved {
		if h != handle {
			keep = append(keep, h)
		}
	}
	if ok {
		keep = append(keep, handle)
	}
	s.Chat.Approved = keep
	a.save()
	return nil
}

// ChatHistory is a room's recent messages and reports, for the control room.
func (a *App) ChatHistory(sid string) ([]ChatMessage, []Report) {
	var reps []Report
	for _, r := range a.Reports("open") {
		if r.Kind == "chat" && r.Stream == sid {
			reps = append(reps, r)
		}
	}
	a.chat.mu.Lock()
	defer a.chat.mu.Unlock()
	return append([]ChatMessage{}, a.chat.roomLocked(sid).recent...), orEmpty(reps)
}

func (c *chatRooms) reset() {
	c.mu.Lock()
	c.rooms = map[string]*room{}
	c.mu.Unlock()
}

// pruneChat drops messages older than each stream's retention from its log.
func (a *App) pruneChat() {
	a.mu.Lock()
	ret := map[string]int{}
	for id, s := range a.st.Streams {
		ret[id] = max(s.Chat.RetentionDays, 1)
	}
	a.mu.Unlock()
	ents, _ := os.ReadDir(a.path("chat"))
	for _, e := range ents {
		sid, ok := strings.CutSuffix(e.Name(), ".jsonl")
		if !ok {
			continue
		}
		days, known := ret[sid]
		if !known {
			os.Remove(a.path("chat", e.Name()))
			continue
		}
		cut := a.now().Add(-time.Duration(days) * 24 * time.Hour)
		a.chat.mu.Lock()
		b, err := os.ReadFile(a.path("chat", e.Name()))
		if err == nil {
			var out []byte
			var last uint64
			dropped := false
			for _, ln := range strings.Split(string(b), "\n") {
				var m ChatMessage
				if json.Unmarshal([]byte(ln), &m) != nil {
					continue
				}
				last = max(last, m.Seq)
				if m.At.After(cut) {
					out = append(out, ln+"\n"...)
				} else if !m.At.IsZero() {
					dropped = true
				}
			}
			if dropped {
				// Numbering goes on from the last message, so a page that reconnects isn't confused.
				mark, _ := json.Marshal(ChatMessage{Seq: last, Deletes: last})
				out = append(append(mark, '\n'), out...)
				_ = writeAtomic(a.path("chat", e.Name()), out, 0o600)
				delete(a.chat.rooms, sid)
			}
		}
		a.chat.mu.Unlock()
	}
}
