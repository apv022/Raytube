package raytube

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/bits"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apv022/raytube/internal/catalog"
	"github.com/apv022/sol/sdk/go/sol"
)

func must[T any](v T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func ptr[T any](v T) *T { return &v }

func post(t *testing.T, url string, in any, out any) int {
	t.Helper()
	b, _ := json.Marshal(in)
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func getJSON(t *testing.T, url string, out any) {
	t.Helper()
	code, b, _ := get(t, url)
	if code != 200 {
		t.Fatalf("%s: %d %s", url, code, b)
	}
	if err := json.Unmarshal(b, out); err != nil {
		t.Fatal(err)
	}
}

// solve does the proof of work a visitor's browser does.
func solve(t *testing.T, n *node) (string, string) {
	var c struct {
		Challenge string
		Bits      int
	}
	getJSON(t, n.pub+"/chat/challenge", &c)
	for i := 0; ; i++ {
		s := strconv.Itoa(i)
		h := sha256.Sum256([]byte(c.Challenge + ":" + s))
		if bits.LeadingZeros64(binary.BigEndian.Uint64(h[:8])) >= c.Bits {
			return c.Challenge, s
		}
	}
}

func visitor(t *testing.T, n *node, handle string) string {
	t.Helper()
	ch, s := solve(t, n)
	var out struct{ Token string }
	if code := post(t, n.pub+"/chat/register", map[string]any{"handle": handle, "challenge": ch, "solution": s}, &out); code != 200 {
		t.Fatalf("register %s: %d", handle, code)
	}
	return out.Token
}

func TestDetailsAreAllOrNothing(t *testing.T) {
	a := must(New(Config{Data: t.TempDir()}))(t)
	ch := must(a.CreateChannel("details", "Details", ""))(t)
	v := &Video{ID: catalog.NewVideoID(), Channel: ch.ID, Title: "Old", Visibility: Private, Duration: 100}
	a.st.Videos[v.ID] = v
	bad := []VideoPatch{
		{Title: ptr("New"), Details: Details{Category: ptr("nonsense")}},
		{Title: ptr("New"), Details: Details{Language: ptr("<b>")}},
		{Title: ptr("New"), Details: Details{Licence: ptr("mine")}},
		{Title: ptr("New"), Details: Details{Chapters: &[]catalog.Chapter{{At: 5, Title: "late start"}}}},
		{Title: ptr("New"), Details: Details{Chapters: &[]catalog.Chapter{{At: 0, Title: "a"}, {At: 200, Title: "past the end"}}}},
		{Title: ptr("New"), Visibility: ptr("everyone")},
		{Title: ptr("New"), Details: Details{Comments: ptr("maybe")}},
	}
	for i, p := range bad {
		if _, err := a.UpdateVideo(v.ID, p); err == nil {
			t.Errorf("patch %d was accepted", i)
		}
		if v.Title != "Old" {
			t.Fatalf("patch %d was refused but changed the title", i)
		}
	}
	got := must(a.UpdateVideo(v.ID, VideoPatch{Details: Details{Tags: &[]string{" #Go ", "go", "Video"}, Category: ptr("science"), Licence: ptr("cc-by")}}))(t)
	if !slices.Equal(got.Tags, []string{"go", "video"}) {
		t.Fatalf("tags: %v", got.Tags)
	}
}

func TestDescriptionChapters(t *testing.T) {
	good := "Hi\n0:00 Start\n0:30 - Middle\n(1:05) End part\nbye"
	if c := DescriptionChapters(good, 120); len(c) != 3 || c[1].At != 30 || c[1].Title != "Middle" || c[2].At != 65 {
		t.Fatalf("%+v", c)
	}
	for _, s := range []string{"0:00 a\n0:30 b", "0:05 a\n0:30 b\n1:00 c", "0:00 a\n0:05 b\n1:00 c", "0:00 a\n0:30 b\n5:00 c", "0:00 a\n1:00 b\n0:30 c"} {
		if c := DescriptionChapters(s, 120); c != nil {
			t.Errorf("%q gave %+v", s, c)
		}
	}
}

// A public video made unlisted and public again used to be both listed and withdrawn, which made
// every follower refuse the catalog.
func TestPublicAgainStaysFollowable(t *testing.T) {
	t.Parallel()
	n, f := startNode(t, t.TempDir()), startNode(t, t.TempDir())
	ch := must(n.CreateChannel("again", "Again", ""))(t)
	v := upload(t, n, ch.ID, "Back again", Public, nil)
	waitReady(t, n, v.ID)
	must(f.Follow(n.pub+"/w/"+ch.ID+"/"+v.ID+"?t=5", FollowOptions{}))(t) // a watch link names the channel too
	waitUntil(t, 20*time.Second, "follow", func() bool { return catalogHas(t, f, ch.ID, v.ID) })
	must(n.UpdateVideo(v.ID, VideoPatch{Visibility: ptr(Unlisted)}))(t)
	waitUntil(t, 20*time.Second, "withdrawal", func() bool {
		c := f.knownCatalogs()[ch.ID]
		return c != nil && len(c.Videos) == 0 && len(c.Withdrawn) == 1
	})
	must(n.UpdateVideo(v.ID, VideoPatch{Visibility: ptr(Public)}))(t)
	waitUntil(t, 20*time.Second, "public again", func() bool {
		c := f.knownCatalogs()[ch.ID]
		return c != nil && len(c.Videos) == 1 && len(c.Withdrawn) == 0
	})
}

func TestPlaylistsArtAndPages(t *testing.T) {
	t.Parallel()
	n, m := startNode(t, t.TempDir()), startNode(t, t.TempDir())
	ch := must(n.CreateChannel("pages", `Pages "><script>alert(1)</script>`, "About & more"))(t)
	hostile := `</title><script>alert(1)</script>`
	v := upload(t, n, ch.ID, hostile, Public, nil)
	w := upload(t, n, ch.ID, "Second", Public, nil)
	p := upload(t, n, ch.ID, "Kept private", Private, nil)
	for _, x := range []string{v.ID, w.ID, p.ID} {
		waitReady(t, n, x)
	}
	pl := must(n.SavePlaylist(ch.ID, Playlist{Title: "Best of", Videos: []string{w.ID, v.ID, w.ID, p.ID}}))(t)
	if !slices.Equal(pl.Videos, []string{w.ID, v.ID, p.ID}) {
		t.Fatalf("playlist: %v", pl.Videos)
	}
	if _, err := n.SavePlaylist(ch.ID, Playlist{Title: "x", Videos: []string{catalog.NewVideoID()}}); err == nil {
		t.Fatal("a playlist took a video that isn't the channel's")
	}
	must(n.SavePlaylist(ch.ID, Playlist{Title: "Hidden list", Videos: []string{v.ID}, Hidden: true}))(t)
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 300, 200)))
	c := must(n.SetChannelArt(ch.ID, "avatar", bytes.NewReader(buf.Bytes())))(t)
	if c.Avatar == nil {
		t.Fatal("no avatar")
	}
	if _, err := n.SetChannelArt(ch.ID, "banner", strings.NewReader("not a picture")); err == nil {
		t.Fatal("a text file became a banner")
	}
	// Everything reaches a follower, and private or hidden things don't.
	must(m.Follow(n.pub+"/c/"+ch.ID, FollowOptions{}))(t)
	waitUntil(t, 20*time.Second, "art on the follower", func() bool {
		code, _, _ := get(t, m.pub+"/c/"+ch.ID+"/art/avatar.jpg")
		return code == 200
	})
	var api struct {
		Playlist struct{ Count int }
		Videos   []Listing
	}
	getJSON(t, m.pub+"/api/playlist/"+ch.ID+"/"+pl.ID, &api)
	if api.Playlist.Count != 2 || len(api.Videos) != 2 || api.Videos[0].ID != w.ID {
		t.Fatalf("playlist on the follower: %+v", api)
	}
	if _, b, _ := get(t, n.pub+"/api/channel/"+ch.ID); bytes.Contains(b, []byte("Hidden list")) || bytes.Contains(b, []byte(p.ID)) {
		t.Fatal("a hidden playlist or private video is in the public channel")
	}
	// Pages carry escaped titles for link previews, and never a live script.
	for _, u := range []string{"/w/" + ch.ID + "/" + v.ID, "/c/" + ch.ID, "/e/" + ch.ID + "/" + v.ID, "/c/" + ch.ID + "/feed.xml", "/p/" + ch.ID + "/" + pl.ID} {
		code, b, h := get(t, n.pub+u)
		if code != 200 || bytes.Contains(b, []byte("<script>alert")) {
			t.Fatalf("%s: %d, script unescaped: %v", u, code, bytes.Contains(b, []byte("<script>alert")))
		}
		if framed := strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors *"); framed != strings.HasPrefix(u, "/e/") {
			t.Fatalf("%s: framing by other sites: %v", u, framed)
		}
	}
	if _, b, _ := get(t, n.pub+"/w/"+ch.ID+"/"+v.ID); !bytes.Contains(b, []byte(`og:image" content="`+n.pub+"/c/")) {
		t.Fatal("no preview picture")
	}
	if code, _, _ := get(t, n.pub+"/w/"+ch.ID+"/"+p.ID); code != 404 {
		t.Fatalf("a private video's page answered %d", code)
	}
	var oe struct{ Type, HTML string }
	getJSON(t, n.pub+"/oembed?url="+n.pub+"/w/"+ch.ID+"/"+w.ID, &oe)
	if oe.Type != "video" || !strings.Contains(oe.HTML, "/e/"+ch.ID+"/"+w.ID) {
		t.Fatalf("oembed: %+v", oe)
	}
	settings(t, n, map[string]any{"no_embeds": true})
	if _, _, h := get(t, n.pub+"/e/"+ch.ID+"/"+v.ID); strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors *") {
		t.Fatal("embeds are off but other sites may still frame the player")
	}
	if _, _, h := get(t, n.pub+"/c/"+ch.ID+"/v/"+v.ID+"/video.mp4?download=1", "Range", "bytes=0-1"); !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") {
		t.Fatalf("download: %q", h.Get("Content-Disposition"))
	}
	if err := n.DeletePlaylist(ch.ID, pl.ID); err != nil {
		t.Fatal(err)
	}
}

func TestCommentsAndReports(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	n := startNode(t, dir)
	ch := must(n.CreateChannel("talk", "Talk", ""))(t)
	v := upload(t, n, ch.ID, "Talk about it", Public, nil)
	prv := upload(t, n, ch.ID, "Not public", Private, nil)
	waitReady(t, n, v.ID)
	waitReady(t, n, prv.ID)
	ann, bob := visitor(t, n, "ann"), visitor(t, n, "bob")
	at := n.pub + "/comments/" + ch.ID + "/" + v.ID
	say := func(tok, text string, parent uint64) (int, Comment) {
		var c Comment
		code := post(t, at, map[string]any{"token": tok, "text": text, "parent": parent}, &c)
		return code, c
	}
	list := func() (out struct {
		Policy   string
		Total    int
		Comments []publicComment
	}) {
		getJSON(t, at, &out)
		return
	}
	code, first := say(ann, "  First!\x00\u202e \n\n\n\nyes ", 0)
	if code != 200 || first.Text != "First!\n\nyes" {
		t.Fatalf("%d %+v", code, first)
	}
	if code, _ := say("made-up-token-made-up", "hi", 0); code != 403 {
		t.Fatalf("a made-up token got %d", code)
	}
	if code, _ := say(ann, "again", 0); code != 429 {
		t.Fatalf("no slow down: %d", code)
	}
	_, reply := say(bob, "Reply", first.Seq)
	if _, err := n.CommentReply(v.ID, reply.Seq, "Thanks from the creator"); err != nil {
		t.Fatal(err)
	}
	if l := list(); l.Total != 3 || len(l.Comments) != 1 || len(l.Comments[0].Replies) != 2 || l.Comments[0].Replies[1].Role != "creator" {
		t.Fatalf("%+v", l)
	}
	// A private video has no public thread, whatever the link.
	if code, _, _ := get(t, n.pub+"/comments/"+ch.ID+"/"+prv.ID); code != 404 {
		t.Fatalf("private thread: %d", code)
	}
	// Blocked words, links and approval hold a comment back.
	must(n.UpdateChannel(ch.ID, ChannelPatch{BlockedWords: &[]string{"Spammy Thing"}, Comments: ptr(CommentsHeld)}))(t)
	cat := visitor(t, n, "cat")
	if _, c := say(cat, "buy SPAMMY-thing now", 0); c.Held == "" {
		t.Fatal("a blocked word went through")
	}
	if l := list(); l.Total != 3 {
		t.Fatal("a held comment is public")
	}
	held := n.Comments(ch.ID, "", true)
	if len(held) != 1 {
		t.Fatalf("held: %+v", held)
	}
	for _, do := range []string{"approve", "pin"} {
		if err := n.CommentDo(v.ID, held[0].Seq, do); err != nil {
			t.Fatal(err)
		}
	}
	if l := list(); l.Total != 4 || !l.Comments[0].Pinned || l.Comments[0].Handle != "cat" {
		t.Fatalf("%+v", l)
	}
	// Reports: of a comment by a named visitor, of a video by anyone who does the work once.
	if code := post(t, at+"/report", map[string]any{"token": bob, "seq": first.Seq, "reason": "spam"}, nil); code != 204 {
		t.Fatalf("report: %d", code)
	}
	c, s := solve(t, n)
	rep := map[string]any{"kind": "video", "channel": ch.ID, "video": v.ID, "reason": "copyright", "note": "mine", "challenge": c, "solution": s}
	if code := post(t, n.pub+"/report", rep, nil); code != 204 {
		t.Fatalf("report: %d", code)
	}
	if code := post(t, n.pub+"/report", rep, nil); code != 400 {
		t.Fatalf("the same work paid for two reports: %d", code)
	}
	rs := n.Reports("open")
	if len(rs) != 2 || rs[0].Reason != "copyright" || rs[1].Handle != "ann" {
		t.Fatalf("%+v", rs)
	}
	if err := n.CloseReport(rs[0].ID, "resolved", "ok"); err != nil {
		t.Fatal(err)
	}
	// A ban covers comments as well as chat, and deleting a comment takes its replies.
	if err := n.ChatBan(ch.ID, "bob", true); err != nil {
		t.Fatal(err)
	}
	if code, _ := say(bob, "still here?", 0); code != 403 {
		t.Fatalf("banned visitor: %d", code)
	}
	if err := n.CommentDo(v.ID, first.Seq, "delete"); err != nil {
		t.Fatal(err)
	}
	// It all survives a restart.
	n.Stop()
	n = startNode(t, dir)
	at = n.pub + "/comments/" + ch.ID + "/" + v.ID
	if l := list(); l.Total != 1 || !l.Comments[0].Pinned || len(n.Reports("open")) != 1 {
		t.Fatalf("after a restart: %+v", l)
	}
	must(n.UpdateVideo(v.ID, VideoPatch{Details: Details{Comments: ptr(CommentsOff)}}))(t)
	if l := list(); l.Policy != CommentsOff || len(l.Comments) != 0 {
		t.Fatalf("off: %+v", l)
	}
}

func TestTrimReplaceThumbnail(t *testing.T) {
	t.Parallel()
	n := startNode(t, t.TempDir())
	ch := must(n.CreateChannel("edit", "Edit", ""))(t)
	v := upload(t, n, ch.ID, "Edited", Public, nil)
	waitReady(t, n, v.ID)
	must(n.SetCaption(v.ID, "en", "English", []byte("1\n00:00:01,000 --> 00:00:02,000\nearly\n\n2\n00:00:03,000 --> 00:00:05,000\nlate\n")))(t)
	must(n.UpdateVideo(v.ID, VideoPatch{Details: Details{Chapters: &[]catalog.Chapter{{At: 0, Title: "A"}, {At: 3, Title: "B"}}}}))(t)
	must(n.ThumbnailAt(v.ID, 4))(t)
	if _, err := n.ThumbnailAt(v.ID, 60); err == nil {
		t.Fatal("a thumbnail from after the end")
	}
	base := n.pub + "/c/" + ch.ID + "/v/" + v.ID + "/"
	_, before, _ := get(t, base+"video.mp4")
	if err := n.TrimVideo(v.ID, 2, 5); err != nil { // no original was kept: from the published rendition
		t.Fatal(err)
	}
	if err := n.TrimVideo(v.ID, 2, 5); err == nil {
		t.Fatal("two edits at once")
	}
	if code, b, _ := get(t, base+"video.mp4"); code == 200 && !bytes.Equal(b, before) {
		t.Fatal("the old address changed content")
	}
	done := func() Video {
		var out Video
		waitUntil(t, 2*time.Minute, "edit", func() bool {
			for _, x := range n.Videos("") {
				if x.ID == v.ID {
					out = x
				}
			}
			if out.Error != "" {
				t.Fatal(out.Error)
			}
			return out.Working == ""
		})
		return out
	}
	d := done()
	if d.Duration < 2.5 || d.Duration > 3.7 {
		t.Fatalf("trimmed to %.2f s", d.Duration)
	}
	if len(d.Chapters) != 2 || d.Chapters[1].At != 1 {
		t.Fatalf("chapters: %+v", d.Chapters)
	}
	if _, b, _ := get(t, base+"cap-en.vtt"); bytes.Contains(b, []byte("early")) || !bytes.Contains(b, []byte("00:00:01.000 --> 00:00:03.000")) {
		t.Fatalf("captions: %s", b)
	}
	if code, _, _ := get(t, base+"video.mp4"); code != 404 {
		t.Fatalf("the untrimmed file is still served: %d", code)
	}
	settings(t, n, map[string]any{"keep_originals": true})
	up := must(n.StartUpload(Partial{Name: "new.mp4", Size: fileSize(clip(t)), Replace: v.ID}))(t)
	b := must(os.ReadFile(clip(t)))(t)
	if _, _, err := n.WriteUpload(up.ID, 0, bytes.NewReader(b)); err != nil {
		t.Fatal(err)
	}
	d = done()
	if d.Duration < 5.8 || d.OrigBytes == 0 {
		t.Fatalf("replaced: %+v", d)
	}
	for _, cut := range [][2]float64{{1, 5}, {1, 3}} { // both cuts work from the kept original
		if err := n.TrimVideo(v.ID, cut[0], cut[1]); err != nil {
			t.Fatal(err)
		}
		d = done()
	}
	if d.Duration < 1.8 || d.Duration > 2.3 || d.CutStart < 1.9 || d.CutStart > 2.1 {
		t.Fatalf("second cut: %.2f s from %.2f", d.Duration, d.CutStart)
	}
	var api struct {
		Manifest catalog.Manifest
	}
	getJSON(t, n.pub+"/api/video/"+ch.ID+"/"+v.ID, &api)
	if api.Manifest.Storyboard == nil {
		t.Fatal("no seek preview")
	}
}

func TestResumableUpload(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	n := startNode(t, dir)
	ch := must(n.CreateChannel("resume", "Resume", ""))(t)
	b := must(os.ReadFile(clip(t)))(t)
	p := must(n.StartUpload(Partial{Name: "../../clip.mp4", Size: int64(len(b)), Meta: NewVideo{Channel: ch.ID, Title: "In pieces", Visibility: Public}}))(t)
	if p.Name != "clip.mp4" {
		t.Fatalf("name %q", p.Name)
	}
	half := len(b) / 2
	// The connection drops half way through.
	if _, _, err := n.WriteUpload(p.ID, 0, io.MultiReader(bytes.NewReader(b[:half]), iotestErr{})); err == nil {
		t.Fatal("a dropped connection went unnoticed")
	}
	n.Stop()
	n = startNode(t, dir)
	ps := n.Partials()
	if len(ps) != 1 || ps[0].Offset != int64(half) {
		t.Fatalf("after a restart: %+v", ps)
	}
	if st, _, err := n.WriteUpload(p.ID, 0, bytes.NewReader(b)); !errors.Is(err, errOffset) || st.Offset != int64(half) {
		t.Fatalf("wrong offset: %v", err)
	}
	_, v, err := n.WriteUpload(p.ID, int64(half), bytes.NewReader(append(b[half:], "extra"...)))
	if err != nil || v == nil {
		t.Fatal(err)
	}
	waitReady(t, n, v.ID)
	if len(n.Partials()) != 0 {
		t.Fatal("the finished upload is still listed")
	}
	if _, err := n.StartUpload(Partial{Name: "big", Size: 1 << 50, Meta: NewVideo{Channel: ch.ID, Title: "Big"}}); err == nil {
		t.Fatal("a petabyte was accepted")
	}
	q := must(n.StartUpload(Partial{Name: "x", Size: 10, Meta: NewVideo{Channel: ch.ID, Title: "x"}}))(t)
	if err := n.CancelUpload(q.ID); err != nil || len(n.Partials()) != 0 {
		t.Fatal("cancel left the upload")
	}
	if err := n.CancelUpload("../state"); err == nil {
		t.Fatal("cancel took a path")
	}
}

type iotestErr struct{}

func (iotestErr) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

func TestImportFromWeb(t *testing.T) {
	t.Parallel()
	b := must(os.ReadFile(clip(t)))(t)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uuid := "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
		switch r.URL.Path {
		case "/clip.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(b)
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html>"))
		case "/api/v1/video-channels/main/videos":
			fmt.Fprintf(w, `{"total":1,"data":[{"uuid":%q,"name":"x"}]}`, uuid)
		case "/api/v1/videos/" + uuid:
			fmt.Fprintf(w, `{"name":"From PeerTube","description":"short...","tags":["One","Two"],"nsfw":true,"language":{"id":"en"},"licence":{"id":1},"streamingPlaylists":[{"files":[{"fileUrl":"%s/clip.mp4","resolution":{"id":360}}]}]}`, srv.URL)
		case "/api/v1/videos/" + uuid + "/description":
			fmt.Fprint(w, `{"description":"The whole description"}`)
		case "/api/v1/videos/" + uuid + "/chapters":
			fmt.Fprint(w, `{"chapters":[{"timecode":0,"title":"One"},{"timecode":3,"title":"Two"}]}`)
		case "/api/v1/videos/" + uuid + "/captions":
			fmt.Fprintf(w, `{"data":[{"language":{"id":"en","label":"English"},"captionPath":"/cap.vtt"}]}`)
		case "/cap.vtt":
			fmt.Fprint(w, "WEBVTT\n\n00:01.000 --> 00:02.000\nHello <script>\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	n := startNode(t, t.TempDir())
	ch := must(n.CreateChannel("import", "Import", ""))(t)
	// A real node refuses private addresses, typed as an IP or behind a redirect.
	if _, err := n.ImportURL(context.Background(), NewVideo{Channel: ch.ID}, srv.URL+"/clip.mp4"); err == nil {
		t.Fatal("fetched from a private address")
	}
	n.cfg.HTTPClient = srv.Client() // the rest runs against the local stand-in
	one := must(n.ImportURL(context.Background(), NewVideo{Channel: ch.ID}, srv.URL+"/clip.mp4"))(t)
	if v := waitReady(t, n, one[0].ID); v.Title != "clip" || v.Visibility != Private {
		t.Fatalf("%+v", v)
	}
	bad := must(n.ImportURL(context.Background(), NewVideo{Channel: ch.ID}, srv.URL+"/page"))(t)
	waitUntil(t, 20*time.Second, "refusal", func() bool {
		for _, v := range n.Videos("") {
			if v.ID == bad[0].ID {
				return v.Status == StatusFailed && strings.Contains(v.Error, "web page")
			}
		}
		return false
	})
	many := must(n.ImportURL(context.Background(), NewVideo{Channel: ch.ID, Visibility: Unlisted}, srv.URL+"/c/main/videos"))(t)
	v := waitReady(t, n, many[0].ID)
	if v.Title != "From PeerTube" || v.Description != "The whole description" || !slices.Equal(v.Tags, []string{"one", "two"}) || v.Licence != "cc-by" ||
		v.Sensitive == "" || len(v.Chapters) != 2 || len(v.Captions) != 1 || v.Language != "en" {
		t.Fatalf("%+v", v)
	}
	if again := must(n.ImportURL(context.Background(), NewVideo{Channel: ch.ID}, srv.URL+"/c/main/videos"))(t); len(again) != 0 {
		t.Fatal("a second import copied the channel twice")
	}
}

func TestLearnedAddressesStayPublic(t *testing.T) {
	a := must(New(Config{Data: t.TempDir()}))(t)
	for _, c := range []struct {
		u     string
		typed []string
		ok    bool
	}{
		{"http://127.0.0.1:80/x", nil, false},
		{"http://192.168.1.1/x", []string{"https://video.example"}, false},
		{"http://192.168.1.1/x", []string{"http://192.168.1.1"}, true},
		{"http://10.0.0.5/x", []string{"http://10.0.0.9:8080"}, true}, // the same private network
		{"http://localhost/x", nil, false}, {"http://nas/x", nil, false}, {"http://nas.local/x", nil, false}, {"http://[::1]/x", nil, false},
		{"http://[::ffff:127.0.0.1]/x", nil, false}, {"http://169.254.169.254/latest", nil, false}, {"http://100.100.1.1/", nil, false}, {"http://0/", nil, false},
		{"https://video.example/x", nil, true}, {"http://abcdef.onion/x", nil, true},
	} {
		if _, err := a.clientFor(c.u, c.typed); (err == nil) != c.ok {
			t.Errorf("%s typed %v: %v", c.u, c.typed, err)
		}
	}
	// A public name that resolves inside is caught when it is dialed.
	if _, err := guardedDial(context.Background(), "tcp", "localhost:80"); !errors.Is(err, errPrivate) {
		t.Fatalf("dialed a private address: %v", err)
	}
}

// fakeTor is a SOCKS5 proxy that knows .onion names, standing in for Tor.
func fakeTor(t *testing.T, names map[string]string) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				b := make([]byte, 512)
				if _, err := io.ReadFull(c, b[:2]); err != nil {
					return
				}
				_, _ = io.ReadFull(c, b[:b[1]])
				_, _ = c.Write([]byte{5, 0})
				if _, err := io.ReadFull(c, b[:5]); err != nil || b[3] != 3 {
					return
				}
				host := make([]byte, int(b[4])+2)
				_, _ = io.ReadFull(c, host)
				to := names[string(host[:len(host)-2])]
				up, err := net.Dial("tcp", to)
				if err != nil {
					_, _ = c.Write([]byte{5, 4, 0, 1, 0, 0, 0, 0, 0, 0})
					return
				}
				defer up.Close()
				_, _ = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
				go func() { _, _ = io.Copy(up, c); up.Close() }()
				_, _ = io.Copy(c, up)
			}()
		}
	}()
	return ln.Addr().String()
}

func TestOnionNodesGoThroughTor(t *testing.T) {
	t.Parallel()
	n := startNode(t, t.TempDir())
	ch := must(n.CreateChannel("hidden", "Hidden", ""))(t)
	onion := strings.Repeat("a", 56) + ".onion"
	tor := fakeTor(t, map[string]string{onion: strings.TrimPrefix(n.pub, "http://")})
	for _, socks := range []string{tor, "socks5://" + tor, "socks5h://" + tor} {
		f := startNode(t, t.TempDir())
		settings(t, f, map[string]any{"tor_socks": socks})
		must(f.Follow("http://"+onion+"/c/"+ch.ID, FollowOptions{}))(t)
		waitUntil(t, 20*time.Second, "onion follow through "+socks, func() bool { return f.knownCatalogs()[ch.ID] != nil })
	}
	if _, err := New(Config{Data: t.TempDir(), Socks: "http://proxy"}); err == nil {
		t.Fatal("an HTTP proxy was taken for Tor")
	}
}

func TestFollowNodeMirrorAndRepair(t *testing.T) {
	t.Parallel()
	n, m, p := startNode(t, t.TempDir()), startNode(t, t.TempDir()), startNode(t, t.TempDir())
	one := must(n.CreateChannel("one", "One", ""))(t)
	two := must(n.CreateChannel("two", "Two", ""))(t)
	v := upload(t, n, one.ID, "Kept twice", Public, nil)
	waitReady(t, n, v.ID)
	settings(t, m, map[string]any{"share_peers": true})
	info := must(m.Discover(context.Background(), n.pub+"/c/"+one.ID, true))(t)
	if len(info.Channels) != 2 || info.Channels[0].Followed {
		t.Fatalf("%+v", info)
	}
	must(m.FollowNode(context.Background(), n.pub, true))(t)
	on := func() bool {
		code, _, _ := get(t, m.pub+"/c/"+one.ID+"/v/"+v.ID+"/master.m3u8")
		return code == 200
	}
	waitUntil(t, time.Minute, "copies", on)
	// A channel the node adds later comes along; one unfollowed by hand stays away.
	if err := m.Unfollow(two.ID, false); err != nil {
		t.Fatal(err)
	}
	three := must(n.CreateChannel("three", "Three", ""))(t)
	m.refreshNodes(context.Background())
	waitUntil(t, 20*time.Second, "the new channel", func() bool { return m.knownCatalogs()[three.ID] != nil })
	if m.knownCatalogs()[two.ID] != nil {
		t.Fatal("an unfollowed channel came back")
	}
	// Addresses on the operator's own network are not passed on.
	if got := must(p.Discover(context.Background(), m.pub, true))(t); len(got.Peers) != 0 {
		t.Fatalf("shared a private address: %+v", got.Peers)
	}
	// The mirror offers its copies; the creator checks and lists it.
	if code := post(t, n.pub+"/mirror-offer", map[string]string{"channel": one.ID, "endpoint": m.pub}, nil); code != 204 {
		t.Fatalf("offer: %d", code)
	}
	if code := post(t, n.pub+"/mirror-offer", map[string]string{"channel": one.ID, "endpoint": "javascript:alert(1)"}, nil); code != 400 {
		t.Fatalf("bad offer: %d", code)
	}
	if _, err := n.AnswerOffer(context.Background(), one.ID, "http://127.0.0.1:1", true); err == nil {
		t.Fatal("listed a mirror that isn't there")
	}
	c := must(n.AnswerOffer(context.Background(), one.ID, m.pub, true))(t)
	if !slices.Contains(c.Endpoints, m.pub) || len(c.Offers) != 0 {
		t.Fatalf("%+v", c)
	}
	h := must(n.Availability(context.Background(), one.ID))(t)
	if len(h) != 2 || !h[0].Self || !h[1].OK || h[1].Videos != 1 {
		t.Fatalf("%+v", h)
	}
	// A damaged copy is found and replaced.
	bad := m.path("mirror", one.ID, v.ID, "video.mp4")
	b := must(os.ReadFile(bad))(t)
	b[len(b)/2] ^= 1
	if err := os.WriteFile(bad, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if k := must(m.VerifyMirror(context.Background(), one.ID))(t); k != 1 || !on() {
		t.Fatalf("replaced %d", k)
	}
	// A caption edit moves only the small files again.
	fi1, _ := os.Stat(bad)
	must(n.SetCaption(v.ID, "en", "English", []byte("1\n00:00:01,000 --> 00:00:02,000\nhi\n")))(t)
	waitUntil(t, 20*time.Second, "caption on the mirror", func() bool {
		code, _, _ := get(t, m.pub+"/c/"+one.ID+"/v/"+v.ID+"/cap-en.vtt")
		return code == 200
	})
	if fi2, err := os.Stat(bad); err != nil || !os.SameFile(fi1, fi2) {
		t.Fatal("the whole video was fetched again for a caption")
	}
	// The origin is lost with its disk. Its channel lives on from the mirror, for a new follower too.
	n.Stop()
	must(p.Follow(m.pub+"/c/"+one.ID, FollowOptions{Mirror: true}))(t)
	waitUntil(t, time.Minute, "a copy from the mirror", func() bool {
		code, _, _ := get(t, p.pub+"/c/"+one.ID+"/v/"+v.ID+"/video.mp4")
		return code == 200
	})
	// Blocking removes the channel and its copies, and keeps it out.
	if err := p.BlockChannel(one.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Follow(m.pub+"/c/"+one.ID, FollowOptions{}); err == nil {
		t.Fatal("followed a blocked channel")
	}
	if _, err := os.Stat(p.path("mirror", one.ID)); err == nil {
		t.Fatal("a blocked channel's copies stayed")
	}
}

func TestClosedChannelReachesMirrors(t *testing.T) {
	t.Parallel()
	n, m := startNode(t, t.TempDir()), startNode(t, t.TempDir())
	ch := must(n.CreateChannel("closing", "Closing", ""))(t)
	v := upload(t, n, ch.ID, "Goes away", Public, nil)
	waitReady(t, n, v.ID)
	must(m.Follow(n.pub+"/c/"+ch.ID, FollowOptions{Mirror: true}))(t)
	dir := m.path("mirror", ch.ID, v.ID)
	waitUntil(t, time.Minute, "a copy", func() bool { _, err := os.Stat(filepath.Join(dir, ".verified")); return err == nil })
	if err := n.DeleteChannel(ch.ID, "wrong", false); err == nil {
		t.Fatal("deleted without the right handle")
	}
	if err := n.DeleteChannel(ch.ID, "@closing", false); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 20*time.Second, "copies gone", func() bool { _, err := os.Stat(dir); return err != nil })
	if len(n.App.Channels()) != 0 || len(n.Videos("")) != 0 {
		t.Fatal("the channel is still there")
	}
	must(n.CreateChannel("closing", "New one", ""))(t) // the handle is free again
}

// repack changes an export the way someone hostile would.
func repack(t *testing.T, in []byte, f func(name string, b []byte) (string, []byte)) []byte {
	gz := must(gzip.NewReader(bytes.NewReader(in)))(t)
	tr := tar.NewReader(gz)
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	tw := tar.NewWriter(zw)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		b, _ := io.ReadAll(tr)
		name, b := f(h.Name, b)
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(b))})
		_, _ = tw.Write(b)
	}
	tw.Close()
	zw.Close()
	return out.Bytes()
}

func TestHostileChannelImport(t *testing.T) {
	t.Parallel()
	n := startNode(t, t.TempDir())
	home := must(n.CreateChannel("home", "Home", ""))(t)
	mine := upload(t, n, home.ID, "Mine", Public, nil)
	waitReady(t, n, mine.ID)
	o := startNode(t, t.TempDir())
	ch := must(o.CreateChannel("guest", "Guest", ""))(t)
	v := upload(t, o, ch.ID, "Guest video", Public, nil)
	waitReady(t, o, v.ID)
	var buf bytes.Buffer
	if err := o.ExportChannel(ch.ID, &buf); err != nil {
		t.Fatal(err)
	}
	key := must(os.ReadFile(n.keyPath(home.ID)))(t)
	text := func(old, new string) func(string, []byte) (string, []byte) {
		return func(name string, b []byte) (string, []byte) {
			if name == "raytube-export.json" {
				b = bytes.ReplaceAll(b, []byte(old), []byte(new))
			}
			return name, b
		}
	}
	for what, f := range map[string]func(string, []byte) (string, []byte){
		"another channel's ID":    text(ch.ID, home.ID),
		"another video's ID":      text(v.ID, mine.ID),
		"a path for an ID":        text(ch.ID, "../../../../tmp/x"),
		"a path for a video ID":   text(v.ID, "../../state"),
		"a changed video file":    func(n string, b []byte) (string, []byte) { return n, flip(n, "video.mp4", b) },
		"a file outside":          func(n string, b []byte) (string, []byte) { return strings.Replace(n, "media/", "../media/", 1), b },
		"an unexpected directory": func(n string, b []byte) (string, []byte) { return strings.Replace(n, "media/", "keys/", 1), b },
		"a script in the handle":  text(`"guest"`, `"<b>"`),
	} {
		if _, err := n.ImportChannel(bytes.NewReader(repack(t, buf.Bytes(), f))); err == nil {
			t.Errorf("imported %s", what)
		}
		if now, _ := os.ReadFile(n.keyPath(home.ID)); !bytes.Equal(now, key) {
			t.Fatalf("%s: the home channel's key changed", what)
		}
		if !catalogHas(t, n, home.ID, mine.ID) || len(n.App.Channels()) != 1 {
			t.Fatalf("%s: this node changed", what)
		}
	}
	if _, err := n.ImportChannel(bytes.NewReader(buf.Bytes()[:buf.Len()/2])); err == nil {
		t.Error("imported half a file")
	}
	if left, _ := filepath.Glob(n.path("upload", "import-*")); len(left) != 0 {
		t.Errorf("left %v", left)
	}
	must(n.ImportChannel(bytes.NewReader(buf.Bytes())))(t)
}

func flip(name, suffix string, b []byte) []byte {
	if strings.HasSuffix(name, suffix) {
		b = append([]byte{}, b...)
		b[len(b)/2] ^= 1
	}
	return b
}

func TestBackupAndRestore(t *testing.T) {
	t.Parallel()
	n, f := startNode(t, t.TempDir()), startNode(t, t.TempDir())
	settings(t, n, map[string]any{"node_name": "Before", "keep_originals": true})
	ch := must(n.CreateChannel("saved", "Saved", ""))(t)
	v := upload(t, n, ch.ID, "Saved video", Public, nil)
	waitReady(t, n, v.ID)
	must(n.CommentReply(v.ID, 0, "kept words"))(t)
	var plain, sealed bytes.Buffer
	if err := n.WriteBackup(&plain, ""); err != nil {
		t.Fatal(err)
	}
	if err := n.WriteBackup(&sealed, "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed.Bytes(), []byte(ch.ID)) {
		t.Fatal("the sealed backup is readable")
	}
	// The follower sees newer catalogs than the backup holds, then the node is lost.
	must(f.Follow(n.pub+"/c/"+ch.ID, FollowOptions{}))(t)
	for i := 0; i < 5; i++ {
		must(n.UpdateChannel(ch.ID, ChannelPatch{Description: ptr(strconv.Itoa(i))}))(t)
	}
	waitUntil(t, 20*time.Second, "follower", func() bool {
		c := f.knownCatalogs()[ch.ID]
		return c != nil && c.Profile.Description == "4"
	})
	n.Stop()

	dir := t.TempDir()
	r := startNode(t, dir)
	damaged := append([]byte{}, sealed.Bytes()...)
	damaged[len(damaged)/2] ^= 1
	cutPlain := plain.Bytes()[:plain.Len()-20]
	cutSealed := sealed.Bytes()[:sealed.Len()-sealChunk]
	for what, c := range map[string]struct {
		b    []byte
		pass string
	}{"wrong passphrase": {sealed.Bytes(), "wrong horse battery"}, "no passphrase": {sealed.Bytes(), ""}, "damaged": {damaged, "correct horse battery"},
		"cut short": {cutPlain, ""}, "cut short and sealed": {cutSealed, "correct horse battery"}, "something else": {[]byte("hello, this is not a backup at all"), ""}} {
		if _, err := r.Restore(bytes.NewReader(c.b), c.pass); err == nil {
			t.Fatalf("%s was restored", what)
		}
		if len(r.App.Channels()) != 0 {
			t.Fatalf("%s left a channel", what)
		}
	}
	must(r.Restore(bytes.NewReader(sealed.Bytes()), "correct horse battery"))(t)
	if !catalogHas(t, r, ch.ID, v.ID) || len(r.Comments("", "", false)) != 1 {
		t.Fatal("restored without the video or its comment")
	}
	if code, _, _ := get(t, r.pub+"/c/"+ch.ID+"/v/"+v.ID+"/video.mp4", "Range", "bytes=0-9"); code != 206 {
		t.Fatalf("restored video: %d", code)
	}
	if err := r.TrimVideo(v.ID, 1, 4); err != nil { // the kept original came along
		t.Fatal(err)
	}
	if _, err := r.Restore(bytes.NewReader(plain.Bytes()), ""); err == nil {
		t.Fatal("restored over a library")
	}
	// The follower takes the restored node's next catalog although it had seen newer ones.
	must(f.Follow(r.pub+"/c/"+ch.ID, FollowOptions{}))(t)
	must(r.UpdateChannel(ch.ID, ChannelPatch{Description: ptr("back")}))(t)
	waitUntil(t, 20*time.Second, "the follower to accept the restored channel", func() bool { return f.knownCatalogs()[ch.ID].Profile.Description == "back" })
	r.Stop()
	r = startNode(t, dir)
	if !catalogHas(t, r, ch.ID, v.ID) {
		t.Fatal("gone after a restart")
	}
	// The same from the command line's entry point.
	if _, err := RestoreDir(filepath.Join(t.TempDir(), "new"), bytes.NewReader(plain.Bytes()), ""); err != nil {
		t.Fatal(err)
	}
}

type fakeSol struct{ sol.API }

func (fakeSol) WhoAmI(context.Context) (sol.WhoAmI, error) {
	return sol.WhoAmI{Device: sol.Device{ID: "host-device"}}, nil
}
func (fakeSol) Devices(context.Context) ([]sol.Device, error) {
	return []sol.Device{{ID: "host-device", Name: "Host"}, {ID: "phone-device", Name: "Phone"}}, nil
}

func TestOnlyAllowedDevicesEdit(t *testing.T) {
	a := must(New(Config{Data: t.TempDir(), API: fakeSol{}, Editor: "laptop-device", DeviceNames: map[string]string{"laptop-device": "Laptop"}}))(t)
	a.learnDevice(context.Background())
	h := a.StudioHandler()
	call := func(method, path, device string, hdr ...string) int {
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Sol-Self", "1")
		r.Header.Set("Sol-Person", "me")
		r.Header.Set("Sol-Device", device)
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	private := [][2]string{{"GET", "/studio"}, {"POST", "/api/studio-action/raytube.channels"}, {"POST", "/_sol/actions/raytube.channels"},
		{"GET", "/api/uploads"}, {"GET", "/preview/aaaaaaaaaaaaaaaa/manifest.json"}, {"GET", "/api/backups/raytube-20260101-000000.rtbackup"},
		{"POST", "/api/restore"}, {"POST", "/api/thumb/aaaaaaaaaaaaaaaa"}, {"POST", "/api/art/x/avatar"}, {"POST", "/api/upload"}, {"DELETE", "/api/uploads/aaaaaaaaaaaaaaaa"}}
	for _, p := range private {
		if c := call(p[0], p[1], "phone-device"); c != 403 {
			t.Errorf("a device that isn't allowed: %v answered %d", p, c)
		}
		if c := call(p[0], p[1], "host-device"); c == 403 {
			t.Errorf("this machine was refused at %v", p)
		}
		if c := call(p[0], p[1], "laptop-device"); c == 403 {
			t.Errorf("the installer's device was refused at %v", p)
		}
		if c := call(p[0], p[1], "", "Sol-Agent", ""); c != 403 && p[1] != "/_sol/actions/raytube.channels" && p[1] != "/api/studio-action/raytube.channels" {
			t.Errorf("a caller without a device: %v answered %d", p, c)
		}
		if strings.HasPrefix(p[1], "/_sol/") {
			continue // agents use actions, under Sol's approval rules
		}
		if c := call(p[0], p[1], "host-device", "Sol-Agent", "agent-key"); c != 403 {
			t.Errorf("an agent: %v answered %d", p, c)
		}
		if c := call(p[0], p[1], "host-device", "Sol-Self", ""); c != 403 {
			t.Errorf("someone else: %v answered %d", p, c)
		}
	}
	for _, p := range []string{"/", "/api/home", "/api/library"} {
		if c := call("GET", p, "phone-device"); c != 200 {
			t.Errorf("the owner's phone can't watch: %s %d", p, c)
		}
	}
	ds := a.StudioDevices(context.Background())
	if len(ds) != 3 || !ds[0].This || ds[1].Name != "Laptop" || !ds[1].Edits || ds[2].ID != "phone-device" || ds[2].Edits || ds[2].Asked.IsZero() {
		t.Fatalf("%+v", ds)
	}
	if err := a.SetEditor("phone-device", true); err != nil {
		t.Fatal(err)
	}
	if c := call("GET", "/studio", "phone-device"); c != 200 {
		t.Fatalf("allowed phone: %d", c)
	}
	// Taking the installer's device off stays that way after a restart.
	for _, d := range []string{"phone-device", "laptop-device"} {
		if err := a.SetEditor(d, false); err != nil {
			t.Fatal(err)
		}
	}
	a.learnDevice(context.Background())
	for _, d := range []string{"phone-device", "laptop-device"} {
		if c := call("POST", "/api/studio-action/raytube.channels", d); c != 403 {
			t.Fatalf("%s kept access: %d", d, c)
		}
	}
	// Settings can't be used to slip an editor in without the action's own approval.
	must(a.UpdateSettings(json.RawMessage(`{"editors":["evil"]}`)))(t)
	if a.trustedDevice("evil") {
		t.Fatal("settings added an editor")
	}
}

func TestLibrarySharedByMyDevices(t *testing.T) {
	a := must(New(Config{Data: t.TempDir()}))(t)
	h := a.StudioHandler()
	do := func(method, body string) (int, Library) {
		r := httptest.NewRequest(method, "/api/library", strings.NewReader(body))
		r.Header.Set("Sol-Self", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var l Library
		_ = json.Unmarshal(w.Body.Bytes(), &l)
		return w.Code, l
	}
	if c, l := do("GET", ""); c != 200 || l.Rev != 0 {
		t.Fatalf("%d %+v", c, l)
	}
	if c, l := do("PUT", `{"rev":0,"data":{"a":1}}`); c != 200 || l.Rev != 1 {
		t.Fatalf("%d %+v", c, l)
	}
	if c, l := do("PUT", `{"rev":0,"data":{"b":1}}`); c != 409 || string(l.Data) != `{"a":1}` {
		t.Fatalf("a stale save: %d %+v", c, l)
	}
	if c, _ := do("PUT", `{"rev":1,"data":[]}`); c != 400 {
		t.Fatalf("not an object: %d", c)
	}
	w := httptest.NewRecorder()
	a.PublicHandler().ServeHTTP(w, httptest.NewRequest("GET", "/api/library", nil))
	if w.Code != 404 {
		t.Fatalf("the library is on the public listener: %d", w.Code)
	}
}

func TestRecordsAreAudited(t *testing.T) {
	a := must(New(Config{Data: t.TempDir()}))(t)
	h := a.StudioHandler()
	act := func(name, args string) int {
		r := httptest.NewRequest("POST", "/api/studio-action/raytube."+name, strings.NewReader(args))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Sol-Self", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Logf("%s: %s", name, w.Body)
		}
		return w.Code
	}
	if c := act("channel.create", `{"handle":"au","name":"Audit me"}`); c != 200 {
		t.Fatal(c)
	}
	act("backup", `{"passphrase":"this is a secret phrase"}`)
	act("settings.update", `{"node_name":"Renamed","tor_socks":"127.0.0.1:9050"}`)
	b, _ := os.ReadFile(a.path("audit.jsonl"))
	if n := len(a.Audit(10)); n != 3 || bytes.Contains(b, []byte("secret")) || bytes.Contains(b, []byte("9050")) {
		t.Fatalf("%d entries: %s", n, b)
	}
	if bs := a.Backups(); len(bs) != 1 || !bs[0].Sealed {
		t.Fatalf("%+v", bs)
	}
	if err := a.DeleteBackup("../state.json"); err == nil {
		t.Fatal("deleted outside the backups")
	}
}

func TestSearchFiltersAndFeed(t *testing.T) {
	a := must(New(Config{Data: t.TempDir()}))(t)
	ch := must(a.CreateChannel("cooking", "Kitchen", ""))(t)
	add := func(title string, dur float64, d func(*Video)) string {
		v := &Video{ID: catalog.NewVideoID(), Channel: ch.ID, Title: title, Visibility: Public, Status: StatusReady, ManifestSHA: strings.Repeat("a", 64), Kind: "vod", Duration: dur, Height: 1080}
		if d != nil {
			d(v)
		}
		a.st.Videos[v.ID] = v
		return v.ID
	}
	soup := add("Soup basics", 100, func(v *Video) { v.Tags, v.Category, v.Language = []string{"soup"}, "food", "en" })
	long := add("A long walk", 3000, func(v *Video) { v.Description = "with soup at the end"; v.Category = "travel" })
	a.mu.Lock()
	if err := a.republishLocked(ch.ID); err != nil {
		t.Fatal(err)
	}
	a.mu.Unlock()
	h := a.PublicHandler()
	ids := func(path string) (out []string) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		var r struct{ Videos []Listing }
		if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		for _, v := range r.Videos {
			out = append(out, v.ID)
		}
		return
	}
	for path, want := range map[string][]string{
		"/api/search?q=soup":                  {soup, long}, // the title match comes first
		"/api/search?q=kitchen+soup":          {soup, long},
		"/api/search?q=soup&length=long":      {long},
		"/api/search?category=food":           {soup},
		"/api/search?tag=soup":                {soup},
		"/api/search?language=en":             {soup},
		"/api/search?q=soup&captions=1":       nil,
		"/api/search?q=nothing":               nil,
		"/api/search?q=soup&limit=1":          {soup},
		"/api/search?q=soup&limit=1&offset=1": {long},
		"/api/feed?c=unknown":                 nil,
	} {
		if got := ids(path); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
	if got := ids("/api/feed?c=" + ch.ID + "," + ch.ID); len(got) != 2 {
		t.Errorf("feed: %v", got)
	}
}

func TestBusyAndCounting(t *testing.T) {
	t.Parallel()
	n := startNode(t, t.TempDir())
	ch := must(n.CreateChannel("count", "Count", ""))(t)
	v := upload(t, n, ch.ID, "Counted", Public, nil)
	waitReady(t, n, v.ID)
	p := "/c/" + ch.ID + "/v/" + v.ID + "/master.m3u8"
	r := httptest.NewRequest("GET", p, nil)
	r.Header.Set("Sol-Self", "1")
	n.StudioHandler().ServeHTTP(httptest.NewRecorder(), r) // the owner watching is no play
	get(t, n.pub+p)
	if got := n.Videos("")[0]; got.Views != 1 || len(got.Daily) != 1 {
		t.Fatalf("%d plays, %v", got.Views, got.Daily)
	}
	settings(t, n, map[string]any{"uplink_mbps": 1})
	if n.busy() {
		t.Fatal("busy with nobody watching")
	}
	n.meter.add(n.now().Add(-time.Minute), 60*1e6/8)
	if !n.busy() {
		t.Fatal("not busy at the full speed of the connection")
	}
}

func TestChatRetention(t *testing.T) {
	now := time.Now()
	var mu sync.Mutex
	a := must(New(Config{Data: t.TempDir(), Now: func() time.Time { mu.Lock(); defer mu.Unlock(); return now }}))(t)
	ch := must(a.CreateChannel("chat", "Chat", ""))(t)
	s, _, err := a.CreateStream(NewStream{Channel: ch.ID, Title: "Live", Chat: ChatConfig{RetentionDays: 2}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := a.ChatSend(s.ID, "creator", "old "+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	now = now.Add(72 * time.Hour)
	mu.Unlock()
	a.pruneChat()
	if m, _ := a.ChatHistory(s.ID); len(m) != 0 {
		t.Fatalf("%d old messages kept", len(m))
	}
	if err := a.ChatSend(s.ID, "creator", "new"); err != nil {
		t.Fatal(err)
	}
	a.pruneChat()
	if m, _ := a.ChatHistory(s.ID); len(m) != 1 || m[0].Seq != 4 {
		t.Fatalf("%+v", m)
	}
}

// A signed catalog with line breaks in its JSON must not break out of the event stream.
func TestCatalogStaysOnOneLine(t *testing.T) {
	a, b := must(New(Config{Data: t.TempDir()}))(t), must(New(Config{Data: t.TempDir()}))(t)
	ch := must(a.CreateChannel("lines", "Lines", ""))(t)
	var pretty bytes.Buffer
	_ = json.Indent(&pretty, a.catalogBytes(ch.ID), "", "\n\ndata: x")
	if !json.Valid(pretty.Bytes()) {
		pretty.Reset()
		_ = json.Indent(&pretty, a.catalogBytes(ch.ID), "", " ")
	}
	if _, err := b.AcceptCatalog(ch.ID, pretty.Bytes()); err != nil {
		t.Fatal(err)
	}
	if bytes.ContainsAny(b.cats[ch.ID], "\n\r") {
		t.Fatal("kept with line breaks")
	}
}
