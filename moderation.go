package raytube

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/apv022/raytube/internal/catalog"
	"github.com/apv022/sol/sdk/go/sol"
)

// Reports, blocks and the record of moderation. All of it is this node's own business: a report
// goes to the operator of the node the viewer is on and nowhere else.

// ReportReasons are the choices the report form offers.
var ReportReasons = []string{"violence", "sexual", "hateful", "dangerous", "child-safety", "spam", "copyright", "privacy", "other"}

// Report is something a viewer flagged.
type Report struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"` // video, channel, comment or chat
	Channel string    `json:"channel"`
	Target  string    `json:"target,omitempty"` // the video or stream
	Title   string    `json:"title,omitempty"`
	Stream  string    `json:"stream,omitempty"`
	Seq     uint64    `json:"seq,omitempty"`
	Handle  string    `json:"handle,omitempty"`
	Text    string    `json:"text,omitempty"`
	Reason  string    `json:"reason"`
	Note    string    `json:"note,omitempty"`
	By      string    `json:"by,omitempty"`
	At      time.Time `json:"at"`
	State   string    `json:"state"` // open, resolved or dismissed
	Answer  string    `json:"answer,omitempty"`
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	return string(r[:min(len(r), n)])
}

func (a *App) addReport(r Report) {
	r.ID, r.At, r.State = randHex(6), a.now().UTC(), "open"
	r.Reason, r.Note, r.Text = clipRunes(cleanText(r.Reason), 200), clipRunes(cleanText(r.Note), 1000), clipRunes(r.Text, 500)
	a.mu.Lock()
	same := 0
	for _, x := range a.st.Reports {
		if x.State == "open" && x.Kind == r.Kind && x.Channel == r.Channel && x.Target == r.Target && x.Seq == r.Seq {
			same++
		}
	}
	// Twenty open reports of one thing say all there is to say; the rest would only be a way to
	// fill the disk.
	if same < 20 {
		a.st.Reports = append(a.st.Reports, &r)
		if len(a.st.Reports) > 2000 {
			i := slices.IndexFunc(a.st.Reports, func(x *Report) bool { return x.State != "open" })
			a.st.Reports = slices.Delete(a.st.Reports, max(i, 0), max(i, 0)+1)
		}
		a.save()
	}
	a.mu.Unlock()
	a.studioEvent("report", map[string]any{"id": r.ID, "kind": r.Kind})
}

// publicReport takes a report of a video or channel. It costs a small proof of work instead of
// an account.
func (a *App) publicReport(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind      string `json:"kind"`
		Channel   string `json:"channel"`
		Video     string `json:"video"`
		Reason    string `json:"reason"`
		Note      string `json:"note"`
		Challenge string `json:"challenge"`
		Solution  string `json:"solution"`
	}
	if !readJSON(r, &in) || !slices.Contains(ReportReasons, in.Reason) || in.Kind != "video" && in.Kind != "channel" {
		chatError(w, 400, "bad_request", "pick what is wrong")
		return
	}
	if !a.chat.checkPoW(in.Challenge, in.Solution) {
		chatError(w, 400, "pow", "that took too long; try again")
		return
	}
	if used, _ := a.chat.usedChallenges(in.Challenge); used {
		chatError(w, 400, "pow", "already sent")
		return
	}
	c := a.knownCatalogs()[in.Channel]
	if c == nil {
		chatError(w, 404, "not_found", "that channel isn't on this node")
		return
	}
	title := c.Profile.Name
	if in.Kind == "video" {
		if e, ok := c.Video(in.Video); ok {
			title = e.Title
		} else if v, _, ok := a.commentVideo(in.Channel, in.Video); ok {
			title = v.Title
		} else {
			chatError(w, 404, "not_found", "that video isn't on this node")
			return
		}
	} else {
		in.Video = ""
	}
	a.addReport(Report{Kind: in.Kind, Channel: in.Channel, Target: in.Video, Title: title, Reason: in.Reason, Note: in.Note})
	w.WriteHeader(204)
}

// Reports lists reports, newest first ("" = every state).
func (a *App) Reports(state string) []Report {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []Report
	for i := len(a.st.Reports) - 1; i >= 0; i-- {
		if r := a.st.Reports[i]; state == "" || r.State == state {
			out = append(out, *r)
		}
	}
	return orEmpty(out)
}

// CloseReport marks a report resolved or dismissed, with a note for yourself.
func (a *App) CloseReport(id, state, answer string) error {
	if state != "resolved" && state != "dismissed" && state != "open" {
		return errf("bad_request", "state must be resolved, dismissed or open")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range a.st.Reports {
		if r.ID == id {
			r.State, r.Answer = state, clipRunes(answer, 500)
			a.save()
			return nil
		}
	}
	return errf("not_found", "no such report")
}

// BlockChannel hides a channel from this node: it is not listed, fetched, mirrored or served.
func (a *App) BlockChannel(ch string, block bool) error {
	if !catalog.ValidChannelID(ch) {
		return errf("bad_request", "not a channel ID")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.st.Channels[ch] != nil {
		return errf("conflict", "this channel is hosted here; delete it instead")
	}
	s := &a.st.Settings
	s.BlockedChannels = slices.DeleteFunc(s.BlockedChannels, func(x string) bool { return x == ch })
	if block {
		s.BlockedChannels = append(s.BlockedChannels, ch)
		if a.st.Remotes[ch] != nil {
			a.dropRemoteLocked(ch)
		}
	}
	a.save()
	return nil
}

func (a *App) blockedLocked(ch string) bool {
	return slices.Contains(a.st.Settings.BlockedChannels, ch)
}

func (a *App) bannedFrom(ch, handle string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.st.Channels[ch]
	return c != nil && slices.Contains(c.ChatBans, handle)
}

// blockedText reports whether text has a word the node or the channel blocks.
func (a *App) blockedText(ch, text string) bool {
	a.mu.Lock()
	words := append([]string{}, a.st.Settings.BlockedWords...)
	if c := a.st.Channels[ch]; c != nil {
		words = append(words, c.BlockedWords...)
	}
	a.mu.Unlock()
	return matchesWords(text, words)
}

// AuditEntry is one line of the moderation and administration record.
type AuditEntry struct {
	At     time.Time      `json:"at"`
	Action string         `json:"action"`
	By     string         `json:"by"`
	About  map[string]any `json:"about,omitempty"`
}

// audited are the actions worth a line: what changes who can do what, or what others see.
var audited = map[string]bool{
	"raytube.channel.create": true, "raytube.channel.delete": true, "raytube.channel.export": true, "raytube.channel.import": true,
	"raytube.channel.moderators": true, "raytube.video.delete": true, "raytube.follow": true, "raytube.unfollow": true,
	"raytube.node.follow": true, "raytube.node.unfollow": true, "raytube.block": true, "raytube.report.close": true,
	"raytube.comment.moderate": true, "raytube.chat.delete": true, "raytube.chat.mute": true, "raytube.chat.ban": true,
	"raytube.settings.update": true, "raytube.public.onion": true, "raytube.backup": true, "raytube.restore": true,
	"raytube.mirror.accept": true, "raytube.stream.rotate_key": true, "raytube.stream.revoke_key": true, "raytube.stream.stop": true,
}

// auditArgs are the arguments that may be recorded: names of things, never text or secrets.
var auditArgs = []string{"channel", "video", "stream", "seq", "handle", "minutes", "unban", "do", "id", "state", "block", "ref", "url",
	"mirror", "endpoint", "live_ingest", "public_listen", "public_url", "guest_chat", "serve_index", "editors", "people"}

func (a *App) audit(name string, c sol.Caller, raw json.RawMessage) {
	if !audited[name] {
		return
	}
	var in map[string]any
	_ = json.Unmarshal(raw, &in)
	about := map[string]any{}
	for _, k := range auditArgs {
		if v, ok := in[k]; ok {
			about[k] = v
		}
	}
	by := "you"
	switch {
	case !c.Self:
		by = "moderator " + c.Person
	case c.IsAgent():
		by = "agent " + c.Agent
	case c.Device != "" && a.localDevice != "" && c.Device != a.localDevice:
		by = "device " + c.Device
	}
	b, _ := json.Marshal(AuditEntry{At: a.now().UTC(), Action: name, By: by, About: about})
	p := a.path("audit.jsonl")
	a.auditMu.Lock()
	defer a.auditMu.Unlock()
	if fileSize(p) > 2<<20 {
		_ = os.Rename(p, p+".old")
	}
	if f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		_, _ = f.Write(append(b, '\n'))
		f.Close()
	}
}

// Audit returns the latest entries, newest first.
func (a *App) Audit(limit int) []AuditEntry {
	a.auditMu.Lock()
	b, _ := os.ReadFile(a.path("audit.jsonl"))
	a.auditMu.Unlock()
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	var out []AuditEntry
	for i := len(lines) - 1; i >= 0 && len(out) < limit; i-- {
		var e AuditEntry
		if json.Unmarshal([]byte(lines[i]), &e) == nil && e.Action != "" {
			out = append(out, e)
		}
	}
	return orEmpty(out)
}
