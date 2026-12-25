package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/apv022/raytube"
	"github.com/apv022/raytube/internal/standalone"
)

// Throttle reads on the real Studio handler, keeping the page, cookies and POST
// on one loopback origin. Only the cancellation fixture uses this listener.
type slowBody struct{ io.ReadCloser }

func (s slowBody) Read(p []byte) (int, error) {
	time.Sleep(10 * time.Millisecond)
	return s.ReadCloser.Read(p[:min(len(p), 32<<10)])
}

// uploadSurvives sends a file through a connection that breaks in the middle, reloads the page,
// carries on from the byte the node has, and at last cancels it.
func uploadSurvives(ctx context.Context, b *browser, d *standalone.Demo, root string, r *report) error {
	const size = 24 << 20 // three pieces
	path := filepath.Join(root, "interrupt.mp4")
	if err := errors.Join(os.WriteFile(path, nil, 0600), os.Truncate(path, size)); err != nil {
		return err
	}
	before := len(d.Origin.App.Videos(""))
	studio := d.Origin.App.StudioHandler()
	var puts atomic.Int32
	srv := httptest.NewServer(standalone.Gate(d.Origin.Token, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == "PUT" && strings.HasPrefix(req.URL.Path, "/api/uploads/") {
			req.Body = slowBody{req.Body}
			if puts.Add(1) == 2 { // the second piece breaks off
				req.Body = struct {
					io.Reader
					io.Closer
				}{io.LimitReader(req.Body, 1<<20), req.Body}
				defer panic(http.ErrAbortHandler)
			}
		}
		studio.ServeHTTP(w, req)
	})))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	defer srv.Close()
	defer srv.CloseClientConnections()
	open := func() error {
		if err := b.navigate(srv.URL + "/studio?token=" + d.Origin.Token + "#/videos"); err != nil {
			return err
		}
		return b.waitJS(ctx, `!!document.querySelector("[data-video]")`, 10*time.Second)
	}
	if err := open(); err != nil {
		return err
	}
	if err := b.eval(`location.hash="#/upload"`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!!document.querySelector("dialog[open] input[type=file]")`, 10*time.Second); err != nil {
		return err
	}
	if err := b.setFile("dialog[open] input[type=file]", path); err != nil {
		return err
	}
	if err := b.eval(`document.querySelector("dialog[open] form").requestSubmit()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `(()=>{const p=document.querySelector(".up progress");return p && p.value>8<<20 && p.value<p.max})()`, 40*time.Second); err != nil {
		return fmt.Errorf("carry on after a dropped connection: %w", err)
	}
	ps := d.Origin.App.Partials()
	if len(ps) != 1 || ps[0].Offset <= 0 || ps[0].Offset >= size {
		return fmt.Errorf("expected one upload under way, got %+v", ps)
	}
	r.set("studio_upload_pieces_before_reload", puts.Load())
	// Reloading loses the browser's hold on the file, not the bytes.
	if err := b.call(b.session, "Page.navigate", map[string]any{"url": "about:blank"}, nil); err != nil {
		return err
	}
	_ = b.call(b.session, "Page.handleJavaScriptDialog", map[string]any{"accept": true}, nil)
	time.Sleep(500 * time.Millisecond)
	if err := open(); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `document.querySelector(".up")?.textContent.includes("Choose the same file")`, 10*time.Second); err != nil {
		return fmt.Errorf("upload waiting after a reload: %w", err)
	}
	was, err := js[float64](b, `document.querySelector(".up progress").value`)
	if err != nil {
		return err
	}
	if err := b.setFile(".up input[type=file]", path); err != nil {
		return err
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`(()=>{const p=document.querySelector(".up progress");return p && p.value>%g})()`, was), 20*time.Second); err != nil {
		return fmt.Errorf("carry on after a reload: %w", err)
	}
	if err := b.eval(`[...document.querySelectorAll(".up button")].find(x=>x.textContent==="Cancel").click()`, nil); err != nil {
		return err
	}
	if err := standalone.WaitFor(ctx, 10*time.Second, func() (bool, error) {
		parts, err := filepath.Glob(filepath.Join(root, "origin", "upload", "*.part*"))
		return len(parts) == 0 && len(d.Origin.App.Partials()) == 0, err
	}); err != nil {
		return fmt.Errorf("cancelled upload left something behind: %w", err)
	}
	if len(d.Origin.App.Videos("")) != before {
		return fmt.Errorf("cancelled upload was queued")
	}
	return b.waitJS(ctx, `!document.querySelector(".up")`, 5*time.Second)
}

func checkUploadedCue(ctx context.Context, b *browser) error {
	if err := b.eval(`RT.player.track||RT.player.toggleCaptions()`, nil); err != nil {
		return err
	}
	return b.waitJS(ctx, `document.querySelector(".p-caps").textContent==="Studio caption test"`, 10*time.Second)
}

// studioEditor changes the new upload like a creator: details, captions, picture.
func studioEditor(ctx context.Context, b *browser, d *standalone.Demo, root, id string) error {
	path := filepath.Join(root, "studio.vtt")
	if err := os.WriteFile(path, []byte("WEBVTT\n\n00:00:00.000 --> 00:00:07.500\nStudio caption test\n"), 0600); err != nil {
		return err
	}
	video := func() raytube.Video {
		for _, v := range d.Origin.App.Videos(d.Channel) {
			if v.ID == id {
				return v
			}
		}
		return raytube.Video{}
	}
	settled := func(what string, ok func(raytube.Video) bool) error {
		if err := standalone.WaitFor(ctx, 15*time.Second, func() (bool, error) { return ok(video()), nil }); err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		return nil
	}
	if err := b.eval(`location.hash="#/video/`+id+`"`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!!document.querySelector("#main .wide-form")`, 10*time.Second); err != nil {
		return err
	}
	if err := b.eval(`(()=>{const f=document.querySelector("#main .wide-form"),by=(l)=>document.getElementById([...f.querySelectorAll("label")].find(x=>x.textContent===l).htmlFor);
		by("Tags").value="fixture, #Second tag";by("Category").value="science";by("Language").value="en";
		[...f.querySelectorAll("button")].find(x=>x.textContent==="Add a chapter").click();const c=f.querySelector(".chapter");c.querySelectorAll("input")[0].value="0:00";c.querySelectorAll("input")[1].value="Start";f.requestSubmit()})()`, nil); err != nil {
		return err
	}
	if err := settled("details", func(v raytube.Video) bool {
		return len(v.Tags) == 2 && v.Category == "science" && v.Language == "en" && len(v.Chapters) == 1
	}); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!document.querySelector("form[data-dirty]")`, 5*time.Second); err != nil {
		return err
	}
	if err := b.eval(`location.hash="#/video/`+id+`/captions"`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!!document.querySelector('#main input[accept*="vtt"]')`, 10*time.Second); err != nil {
		return err
	}
	if err := b.setFile(`#main input[accept*="vtt"]`, path); err != nil {
		return err
	}
	if err := b.eval(`(()=>{const f=document.querySelector("#main form");f.querySelector("select").value="en";f.requestSubmit()})()`, nil); err != nil {
		return err
	}
	if err := settled("captions", func(v raytube.Video) bool { return len(v.Captions) == 1 && v.Captions[0].Lang == "en" }); err != nil {
		return err
	}
	if err := b.eval(`location.hash="#/video/`+id+`/edit"`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `[...document.querySelectorAll("#main button")].some(x=>x.textContent==="Use this moment") && RT.state==="ready"`, 10*time.Second); err != nil {
		return err
	}
	if err := b.eval(`RT.player.seekTo(4)`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `RT.video.currentTime>3.5 && RT.video.readyState>=2`, 15*time.Second); err != nil {
		return fmt.Errorf("Studio preview: %w", err)
	}
	if err := b.eval(`RT.video.pause();[...document.querySelectorAll("#main button")].find(x=>x.textContent==="Use this moment").click()`, nil); err != nil {
		return err
	}
	return settled("picture", func(v raytube.Video) bool { return v.CustomThumb })
}

// The short Studio clip fits entirely in memory. Reopen it from the mirror
// after the separate, longer playback test has taken the origin offline.
func mirroredUpload(ctx context.Context, b *browser, d *standalone.Demo) error {
	for _, v := range d.Origin.App.Videos(d.Channel) {
		if v.Title != "Uploaded in the studio" {
			continue
		}
		if err := b.navigate(d.Mirror.Public + "/w/" + d.Channel + "/" + v.ID); err != nil {
			return err
		}
		if err := b.waitJS(ctx, watchReady, 15*time.Second); err != nil {
			return err
		}
		if err := tapPlay(b); err != nil {
			return err
		}
		if err := waitPlaying(ctx, b, 1, 20*time.Second); err != nil {
			return err
		}
		if err := b.waitJS(ctx, `RT.source===location.origin`, 5*time.Second); err != nil {
			return err
		}
		return checkUploadedCue(ctx, b)
	}
	return fmt.Errorf("Studio upload missing")
}
