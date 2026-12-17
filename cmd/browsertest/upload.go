package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"time"

	"github.com/apv022/raytube/internal/standalone"
)

// Throttle reads on the real Studio handler, keeping the page, cookies and POST
// on one loopback origin. Only the cancellation fixture uses this listener.
type slowBody struct{ io.ReadCloser }

func (s slowBody) Read(p []byte) (int, error) {
	time.Sleep(10 * time.Millisecond)
	return s.ReadCloser.Read(p[:min(len(p), 32<<10)])
}

func cancelUpload(ctx context.Context, b *browser, d *standalone.Demo, root string, r *report) error {
	const size = 32 << 20 // larger than loopback socket buffers
	path := filepath.Join(root, "interrupt.mp4")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		return err
	}
	if err := os.Truncate(path, size); err != nil {
		return err
	}
	before := len(d.Origin.App.Videos(""))
	done := make(chan struct{}, 1)
	studio := d.Origin.App.StudioHandler()
	srv := httptest.NewServer(standalone.Gate(d.Origin.Token, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == "POST" && req.URL.Path == "/api/upload" {
			req.Body = slowBody{req.Body}
			defer func() { done <- struct{}{} }()
		}
		studio.ServeHTTP(w, req)
	})))
	defer srv.Close()
	defer srv.CloseClientConnections()
	if err := b.navigate(srv.URL + "/studio?token=" + d.Origin.Token); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!!document.querySelector(".vrow")`, 10*time.Second); err != nil {
		return err
	}
	if err := b.eval(`location.hash="#upload"`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!!document.querySelector("form input[type=file]")`, 10*time.Second); err != nil {
		return err
	}
	if err := b.setFile("form input[type=file]", path); err != nil {
		return err
	}
	if err := b.eval(`document.querySelector("main form").requestSubmit()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `(()=>{const p=document.querySelector("main progress");return p.value>0 && p.value<1 && !p.hidden})()`, 10*time.Second); err != nil {
		return err
	}
	pattern := filepath.Join(root, "origin", "upload", "*.part")
	parts, err := filepath.Glob(pattern)
	if err != nil || len(parts) != 1 {
		return fmt.Errorf("expected one partial upload, got %v (%v)", parts, err)
	}
	info, err := os.Stat(parts[0])
	if err != nil {
		return err
	}
	if info.Size() <= 0 || info.Size() >= size {
		return fmt.Errorf("unexpected partial length %d", info.Size())
	}
	r.set("studio_cancel_partial_bytes", info.Size())
	if err := b.eval(`[...document.querySelectorAll("main button")].find(x=>x.textContent==="Cancel upload"&&!x.hidden).click()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `document.querySelector("main [role=status]").textContent.includes("Transfer stopped") && !document.querySelector("main button[type=submit]").disabled && document.querySelector("main input[type=file]").files.length===1`, 5*time.Second); err != nil {
		return err
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		return fmt.Errorf("aborted upload handler still running")
	}
	if _, err := os.Stat(parts[0]); !os.IsNotExist(err) {
		return fmt.Errorf("partial upload remained: %v", err)
	}
	if len(d.Origin.App.Videos("")) != before {
		return fmt.Errorf("aborted video queued")
	}
	return nil
}

func checkUploadedCue(ctx context.Context, b *browser) error {
	return b.waitJS(ctx, `(()=>{const t=RT.video.textTracks[0]; if(!t)return false;t.mode="showing";return t.cues?.[0]?.text==="Studio caption test"})()`, 10*time.Second)
}

func studioCaption(ctx context.Context, b *browser, d *standalone.Demo, root, href string) error {
	// Native dialog close events require a rendering opportunity in the active tab.
	if err := b.call(b.session, "Page.bringToFront", nil, nil); err != nil {
		return err
	}
	path := filepath.Join(root, "studio.vtt")
	if err := os.WriteFile(path, []byte("WEBVTT\n\n00:00:00.000 --> 00:00:06.000\nStudio caption test\n"), 0600); err != nil {
		return err
	}
	if err := b.eval(`[...document.querySelectorAll(".vrow")].find(r=>r.textContent.includes("Uploaded in the studio")).querySelector(".act button").click()`, nil); err != nil {
		return err
	}
	const selector = `sol-dialog dialog[open] input[accept*="vtt"]`
	if err := b.waitJS(ctx, fmt.Sprintf(`!!document.querySelector(%q)?.getClientRects().length`, selector), 5*time.Second); err != nil {
		return err
	}
	if err := b.setFile(selector, path); err != nil {
		return err
	}
	if err := b.eval(`[...document.querySelectorAll("dialog button")].find(x=>x.textContent==="Add captions").click()`, nil); err != nil {
		return err
	}
	if err := standalone.WaitFor(ctx, 10*time.Second, func() (bool, error) {
		for _, v := range d.Origin.App.Videos(d.Channel) {
			if v.Title == "Uploaded in the studio" && len(v.Captions) == 1 {
				return true, nil
			}
		}
		return false, nil
	}); err != nil {
		return err
	}
	if err := b.eval(`document.querySelector('dialog button[aria-label="Close"]').click()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!document.querySelector("sol-dialog")`, 5*time.Second); err != nil {
		return err
	}
	if err := b.viewport(390, 844, true); err != nil {
		return err
	}
	if err := b.navigate(d.Origin.Studio + "/"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`[...document.querySelectorAll("main a.card")].some(a=>a.pathname===new URL(%q).pathname)`, href), 10*time.Second); err != nil {
		return err
	}
	if err := b.eval(fmt.Sprintf(`[...document.querySelectorAll("main a.card")].find(a=>a.pathname===new URL(%q).pathname).click()`, href), nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, watchReady, 15*time.Second); err != nil {
		return err
	}
	if err := tapPlay(b); err != nil {
		return err
	}
	if err := waitPlaying(ctx, b, 1, 15*time.Second); err != nil {
		return err
	}
	if err := checkUploadedCue(ctx, b); err != nil {
		return err
	}
	if err := b.eval(`[...document.querySelectorAll("main button")].find(x=>x.textContent==="Save for later").click();document.querySelector(".meta a.ch").click()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!!document.querySelector('main button[aria-pressed="false"]')`, 10*time.Second); err != nil {
		return err
	}
	if err := b.eval(`document.querySelector('main button[aria-pressed="false"]').click()`, nil); err != nil {
		return err
	}
	if err := b.navigate(d.Origin.Studio + "/subscriptions"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`[...document.querySelectorAll("main a")].some(a=>a.pathname===%q)`, "/c/"+d.Channel), 10*time.Second); err != nil {
		return err
	}
	if err := b.navigate(d.Origin.Studio + "/watch-later"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`[...document.querySelectorAll("main ol a")].some(a=>a.pathname===new URL(%q).pathname)`, href), 10*time.Second); err != nil {
		return err
	}
	if err := b.viewport(1280, 800, false); err != nil {
		return err
	}
	if err := b.navigate(d.Origin.Studio + "/studio"); err != nil {
		return err
	}
	return b.waitJS(ctx, `!!document.querySelector(".vrow")`, 10*time.Second)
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
