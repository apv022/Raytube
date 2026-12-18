package raytube

import (
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/apv022/sol/sdk/go/sol"
)

// ManifestJSON is RayTube's app.json.
//
//go:embed app.json
var ManifestJSON []byte

// moderationActions may also be called by a channel's moderators (Sol people the creator
// named), from their own Sol. Every other action is for the owner's own devices and agents.
var moderationActions = map[string]bool{"raytube.chat.history": true, "raytube.chat.delete": true,
	"raytube.chat.mute": true, "raytube.chat.ban": true, "raytube.streams": true}

func (a *App) registerActions(act *sol.Actions) {
	h := func(name string, f sol.ActionFunc) {
		act.Handle(name, func(ctx context.Context, c sol.Call) (any, error) {
			if !c.Caller.Self && !(moderationActions[name] && c.Caller.Person != "") {
				return nil, sol.Errorf("forbidden", "only your own devices and agents can use RayTube's studio")
			}
			if c.DryRun {
				return map[string]any{"dry_run": true, "action": name}, nil
			}
			return f(ctx, c)
		})
	}
	h("raytube.status", func(ctx context.Context, c sol.Call) (any, error) { return a.Status(), nil })
	h("raytube.channels", func(ctx context.Context, c sol.Call) (any, error) { return a.Channels(), nil })
	h("raytube.channel.create", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct{ Handle, Name, Description string }
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		return a.CreateChannel(in.Handle, in.Name, in.Description)
	})
	h("raytube.channel.update", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct {
			Channel string `json:"channel"`
			ChannelPatch
		}
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		return a.UpdateChannel(in.Channel, in.ChannelPatch)
	})
	h("raytube.channel.export", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct{ Channel, Path string }
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		if !filepath.IsAbs(in.Path) {
			return nil, errf("bad_request", "path must be absolute")
		}
		f, err := os.OpenFile(in.Path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, errf("bad_request", "cannot create %s (it must not exist yet)", in.Path)
		}
		err = a.ExportChannel(in.Channel, f)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(in.Path)
			return nil, err
		}
		return map[string]string{"path": in.Path, "note": "this file holds the channel key; keep it private"}, nil
	})
	h("raytube.channel.import", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct{ Path string }
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		f, err := os.Open(in.Path)
		if err != nil {
			return nil, errf("bad_request", "cannot open %s", in.Path)
		}
		defer f.Close()
		return a.ImportChannel(f)
	})
	h("raytube.channel.moderators", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct {
			Channel string   `json:"channel"`
			People  []string `json:"people"`
		}
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		ch := a.st.Channels[in.Channel]
		if ch == nil {
			return nil, errf("not_found", "no such channel")
		}
		ch.Moderators = append([]string{}, in.People...)
		a.save()
		return ch, nil
	})
	h("raytube.videos", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct{ Channel string }
		_ = c.Decode(&in)
		return a.Videos(in.Channel), nil
	})
	h("raytube.video.import", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct {
			NewVideo
			Path      string `json:"path"`
			PublishAt string `json:"publish_at"`
		}
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		if in.PublishAt != "" {
			t, err := time.Parse(time.RFC3339, in.PublishAt)
			if err != nil {
				return nil, errf("bad_request", "publish_at must be RFC 3339")
			}
			in.NewVideo.PublishAt = &t
		}
		return a.ImportFile(in.NewVideo, in.Path)
	})
	h("raytube.video.update", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct {
			Video         string  `json:"video"`
			Title         *string `json:"title"`
			Description   *string `json:"description"`
			Visibility    *string `json:"visibility"`
			PublishAt     string  `json:"publish_at"`
			ClearSchedule bool    `json:"clear_schedule"`
		}
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		p := VideoPatch{Title: in.Title, Description: in.Description, Visibility: in.Visibility, ClearSchedule: in.ClearSchedule}
		if in.PublishAt != "" {
			t, err := time.Parse(time.RFC3339, in.PublishAt)
			if err != nil {
				return nil, errf("bad_request", "publish_at must be RFC 3339")
			}
			p.PublishAt = &t
		}
		return a.UpdateVideo(in.Video, p)
	})
	h("raytube.video.caption", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct{ Video, Lang, Label, Text string }
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		if strings.TrimSpace(in.Text) == "" {
			return a.RemoveCaption(in.Video, in.Lang)
		}
		return a.SetCaption(in.Video, in.Lang, in.Label, []byte(in.Text))
	})
	h("raytube.video.retry", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct{ Video string }
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, a.RetryVideo(in.Video)
	})
	h("raytube.video.delete", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct{ Video string }
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, a.DeleteVideo(in.Video)
	})
	h("raytube.jobs", func(ctx context.Context, c sol.Call) (any, error) { return a.Jobs(), nil })
	h("raytube.remotes", func(ctx context.Context, c sol.Call) (any, error) { return a.Remotes(), nil })
	h("raytube.follow", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct {
			Ref string `json:"ref"`
			FollowOptions
		}
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		return a.Follow(in.Ref, in.FollowOptions)
	})
	h("raytube.unfollow", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct {
			Channel    string `json:"channel"`
			KeepFollow bool   `json:"keep_follow"`
		}
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, a.Unfollow(in.Channel, in.KeepFollow)
	})
	h("raytube.index.refresh", func(ctx context.Context, c sol.Call) (any, error) {
		n, err := a.RefreshIndex(ctx)
		out := map[string]any{"channels": n}
		if err != nil {
			out["error"] = err.Error()
		}
		return out, nil
	})
	h("raytube.streams", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct{ Channel string }
		_ = c.Decode(&in)
		if !c.Caller.Self {
			return a.Streams(in.Channel, c.Caller.Person), nil
		}
		return a.Streams(in.Channel, ""), nil
	})
	h("raytube.stream.create", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct {
			NewStream
			Scheduled string `json:"scheduled"`
		}
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		if in.Scheduled != "" {
			t, err := time.Parse(time.RFC3339, in.Scheduled)
			if err != nil {
				return nil, errf("bad_request", "scheduled must be RFC 3339")
			}
			in.NewStream.Scheduled = &t
		}
		s, key, err := a.CreateStream(in.NewStream)
		if err != nil {
			return nil, err
		}
		return a.ingestInfo(s, key), nil
	})
	h("raytube.stream.update", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct {
			Stream     string      `json:"stream"`
			Title      *string     `json:"title"`
			Visibility *string     `json:"visibility"`
			Scheduled  string      `json:"scheduled"`
			Replay     *bool       `json:"replay"`
			Chat       *ChatConfig `json:"chat"`
		}
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		p := StreamPatch{Title: in.Title, Visibility: in.Visibility, Replay: in.Replay}
		if in.Chat != nil {
			a.mu.Lock()
			if s := a.st.Streams[in.Stream]; s != nil {
				in.Chat.Approved, in.Chat.Muted = s.Chat.Approved, s.Chat.Muted
			}
			a.mu.Unlock()
			p.Chat = in.Chat
		}
		if in.Scheduled != "" {
			t, err := time.Parse(time.RFC3339, in.Scheduled)
			if err != nil {
				return nil, errf("bad_request", "scheduled must be RFC 3339")
			}
			p.Scheduled = &t
		}
		return a.UpdateStream(in.Stream, p)
	})
	h("raytube.stream.rotate_key", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct{ Stream string }
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		key, err := a.RotateStreamKey(in.Stream)
		if err != nil {
			return nil, err
		}
		a.mu.Lock()
		s := *a.st.Streams[in.Stream]
		a.mu.Unlock()
		return a.ingestInfo(&s, key), nil
	})
	h("raytube.stream.revoke_key", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct{ Stream string }
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, a.RevokeStreamKey(in.Stream)
	})
	h("raytube.stream.stop", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct{ Stream string }
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		return a.StopStream(in.Stream)
	})
	h("raytube.stream.delete", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct{ Stream string }
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, a.DeleteStream(in.Stream)
	})
	h("raytube.chat.history", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct{ Stream string }
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		if err := a.mayModerate(c.Caller, in.Stream, ""); err != nil {
			return nil, err
		}
		msgs, reps := a.ChatHistory(in.Stream)
		return map[string]any{"messages": orEmpty(msgs), "reports": orEmpty(reps)}, nil
	})
	h("raytube.chat.send", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct{ Stream, Text string }
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, a.ChatSend(in.Stream, "creator", in.Text)
	})
	h("raytube.chat.delete", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct {
			Stream string `json:"stream"`
			Seq    uint64 `json:"seq"`
		}
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		if err := a.mayModerate(c.Caller, in.Stream, ""); err != nil {
			return nil, err
		}
		by := "creator"
		if !c.Caller.Self {
			by = "moderator"
		}
		return map[string]bool{"ok": true}, a.ChatDelete(in.Stream, in.Seq, by)
	})
	h("raytube.chat.mute", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct {
			Stream, Handle string
			Minutes        int
		}
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		if err := a.mayModerate(c.Caller, in.Stream, ""); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, a.ChatMute(in.Stream, in.Handle, in.Minutes)
	})
	h("raytube.chat.ban", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct {
			Channel, Handle string
			Unban           bool
		}
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		if err := a.mayModerate(c.Caller, "", in.Channel); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, a.ChatBan(in.Channel, in.Handle, !in.Unban)
	})
	h("raytube.chat.approve", func(ctx context.Context, c sol.Call) (any, error) {
		var in struct {
			Stream, Handle string
			Remove         bool
		}
		if err := c.Decode(&in); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, a.ChatApprove(in.Stream, in.Handle, !in.Remove)
	})
	h("raytube.settings", func(ctx context.Context, c sol.Call) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.st.Settings, nil
	})
	h("raytube.settings.update", func(ctx context.Context, c sol.Call) (any, error) {
		return a.UpdateSettings(c.Args)
	})
	h("raytube.public.onion", func(ctx context.Context, c sol.Call) (any, error) { return a.PublishOnion(ctx) })
}

// mayModerate allows the owner, or a Sol person the channel named as moderator.
func (a *App) mayModerate(c sol.Caller, stream, channel string) error {
	if c.Self {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if stream != "" {
		if s := a.st.Streams[stream]; s != nil {
			channel = s.Channel
		}
	}
	if ch := a.st.Channels[channel]; ch != nil {
		for _, m := range ch.Moderators {
			if m == c.Person {
				return nil
			}
		}
	}
	return errf("forbidden", "you don't moderate this channel")
}

// ingestInfo is what OBS needs: the server URL and the stream key (shown once).
func (a *App) ingestInfo(s *Stream, key string) map[string]any {
	a.mu.Lock()
	addr := a.st.Settings.RTMPListen
	a.mu.Unlock()
	return map[string]any{"stream": s, "server": "rtmp://" + addr, "stream_key": s.ID + "?key=" + key,
		"note": "Paste server and stream key into OBS (Settings, Stream, Custom). The key is shown only now."}
}

// ChannelInfo is a channel with its usage.
type ChannelInfo struct {
	*Channel
	Used  int64 `json:"used_bytes"`
	Quota int64 `json:"quota_bytes_effective"`
}

// Channels lists hosted channels.
func (a *App) Channels() []ChannelInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []ChannelInfo
	for _, c := range a.st.Channels {
		q := a.st.Settings.ChannelQuota
		if c.Quota > 0 {
			q = c.Quota
		}
		cc := *c
		out = append(out, ChannelInfo{Channel: &cc, Used: a.usageLocked(c.ID), Quota: q})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Handle < out[j].Handle })
	return orEmpty(out)
}

// Videos lists videos, newest first.
func (a *App) Videos(channel string) []Video {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []Video
	for _, v := range a.st.Videos {
		if channel == "" || v.Channel == channel {
			out = append(out, *v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return orEmpty(out)
}

// Jobs lists media jobs, newest first.
func (a *App) Jobs() []Job {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []Job
	for i := len(a.st.Jobs) - 1; i >= 0; i-- {
		out = append(out, *a.st.Jobs[i])
	}
	return orEmpty(out)
}

// Remotes lists followed, mirrored and indexed channels.
func (a *App) Remotes() []Remote {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []Remote
	for _, r := range a.st.Remotes {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Handle < out[j].Handle })
	return orEmpty(out)
}

// Streams lists livestreams; with person set, only those of channels that person moderates.
func (a *App) Streams(channel, person string) []Stream {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []Stream
	for _, s := range a.st.Streams {
		if channel != "" && s.Channel != channel {
			continue
		}
		if person != "" {
			ok := false
			if ch := a.st.Channels[s.Channel]; ch != nil {
				for _, m := range ch.Moderators {
					ok = ok || m == person
				}
			}
			if !ok {
				continue
			}
		}
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return orEmpty(out)
}

// Status is the operator's overview.
func (a *App) Status() map[string]any {
	a.mu.Lock()
	s := a.st.Settings
	jobs := map[string]int{}
	for _, j := range a.st.Jobs {
		jobs[j.State]++
	}
	used := a.usageLocked("")
	var mirrored int64
	for _, r := range a.st.Remotes {
		mirrored += r.Bytes
	}
	egress := a.st.Egress
	open := a.public != nil
	nch, nv := len(a.st.Channels), len(a.st.Videos)
	a.mu.Unlock()
	out := map[string]any{
		"node": s.NodeName, "channels": nch, "videos": nv,
		"storage": map[string]any{"used_bytes": used, "mirrored_bytes": mirrored, "node_quota_bytes": s.NodeQuota,
			"channel_quota_bytes": s.ChannelQuota, "disk_free_bytes": diskFree(a.cfg.Data), "data_dir": a.cfg.Data},
		"jobs":   jobs,
		"public": map[string]any{"listen": s.PublicListen, "url": s.PublicURL, "open": open},
		"egress": map[string]any{"total_bytes": egress, "per_minute_last_hour": meter.lastHour(a.now())},
		"live":   a.live.status(),
		"os":     runtime.GOOS + "/" + runtime.GOARCH,
	}
	if a.tools != nil {
		out["ffmpeg"] = map[string]any{"version": a.tools.Version, "encoder": a.tools.Encoder, "gpl_build": a.tools.GPL,
			"sandbox": a.tools.Sandbox, "path": a.tools.FFmpeg}
	} else {
		out["ffmpeg"] = map[string]any{"error": "FFmpeg not found: install ffmpeg (it provides ffprobe too)"}
	}
	return out
}

// UpdateSettings applies an operator settings change (JSON object of fields to change).
func (a *App) UpdateSettings(raw json.RawMessage) (Settings, error) {
	a.mu.Lock()
	old := a.st.Settings
	next := old
	if err := json.Unmarshal(raw, &next); err != nil {
		a.mu.Unlock()
		return old, errf("bad_request", "%v", err)
	}
	if next.PublicURL != "" && !validEndpoint(strings.TrimRight(next.PublicURL, "/")) {
		a.mu.Unlock()
		return old, errf("bad_request", "public_url must be an http:// or https:// URL")
	}
	next.PublicURL = strings.TrimRight(next.PublicURL, "/")
	for _, p := range next.IndexPeers {
		if !validEndpoint(strings.TrimRight(p, "/")) {
			a.mu.Unlock()
			return old, errf("bad_request", "index peers must be http:// or https:// URLs")
		}
	}
	if next.MaxRenditions < 1 || next.MaxRenditions > 5 || next.JobThreads < 1 || next.JobThreads > 64 || next.JobTimeoutMin < 1 {
		a.mu.Unlock()
		return old, errf("bad_request", "max_renditions is 1 to 5, job_threads 1 to 64, job_timeout_minutes at least 1")
	}
	a.st.Settings = next
	if next.PublicURL != old.PublicURL {
		for id := range a.st.Channels {
			_ = a.republishLocked(id)
		}
	}
	a.save()
	a.mu.Unlock()
	if next.PublicListen != old.PublicListen {
		a.closePublic()
		if next.PublicListen != "" {
			if _, err := a.ServePublic(next.PublicListen); err != nil {
				return next, err
			}
		}
	}
	if next.LiveIngest != old.LiveIngest || next.RTMPListen != old.RTMPListen {
		a.live.stop()
		if a.ctx != nil {
			if err := a.live.start(a.ctx); err != nil {
				return next, err
			}
		}
	}
	return next, nil
}

// PublishOnion asks Sol to publish the public listener as an onion (the person approves it in
// Sol's Inbox), or, once published, adopts its address as the public URL.
func (a *App) PublishOnion(ctx context.Context) (map[string]any, error) {
	if a.cfg.API == nil {
		return nil, errf("unavailable", "not running under Sol")
	}
	a.mu.Lock()
	listen := a.st.Settings.PublicListen
	a.mu.Unlock()
	a.mu.Lock()
	open := a.public != nil
	a.mu.Unlock()
	if listen == "" || !open {
		return nil, errf("conflict", "turn on the public listener first (settings public_listen)")
	}
	res, err := a.cfg.API.CallAction(ctx, sol.ActionCall{Action: "sol.onions.list"})
	if err == nil {
		var list []struct {
			Name    string `json:"name"`
			Port    int    `json:"port"`
			Address string `json:"address"`
		}
		_ = json.Unmarshal(res.Output, &list)
		for _, o := range list {
			if o.Name == AppID && o.Address != "" {
				u := "http://" + strings.TrimSuffix(o.Address, "/")
				if !strings.HasSuffix(u, ".onion") && !strings.Contains(o.Address, ".onion") {
					u += ".onion"
				}
				raw, _ := json.Marshal(map[string]string{"public_url": u})
				if _, err := a.UpdateSettings(raw); err != nil {
					return nil, err
				}
				return map[string]any{"address": u, "published": true}, nil
			}
		}
	}
	port := listen[strings.LastIndex(listen, ":")+1:]
	args, _ := json.Marshal(map[string]any{"name": AppID, "port": atoiDefault(port, 0)})
	res, err = a.cfg.API.CallAction(ctx, sol.ActionCall{Action: "sol.onions.host", Args: args})
	if err != nil {
		return nil, err
	}
	if res.Approval != "" {
		return map[string]any{"approval": res.Approval, "note": "Approve it in Sol's Inbox, then run this again to use the address."}, nil
	}
	return map[string]any{"published": true, "note": "Tor is publishing it; run this again in a minute to use the address."}, nil
}

func atoiDefault(s string, d int) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return d
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// IconSVG is the launcher artwork packaged by service install.
//
//go:embed icon.svg
var IconSVG []byte
