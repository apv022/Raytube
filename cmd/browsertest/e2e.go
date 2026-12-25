package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/raytube/internal/standalone"
)

// e2e sets up the same two-node demo as `raytube demo` and drives the real public pages:
//
//   - desktop: play the origin's watch page, check renditions, captions, Range, then seek
//   - phone viewport: play and seek the mirror's watch page, no sideways scrolling
//   - live: the live page plays, latency is measured, two browsers chat with each other
//   - the publisher drops and comes back; viewers see "reconnecting" then live again
//   - the stream ends and its replay plays
//   - the origin's public listener closes mid-playback and the player moves to the mirror
//
// It prints a JSON report and stops at the first check that does not hold.
func e2e(ctx context.Context, b *browser, args []string) error {
	fs := flag.NewFlagSet("e2e", flag.ExitOnError)
	out := fs.String("out", "", "directory for screenshots and the report (default: a temporary one)")
	seconds := fs.Int("clip-seconds", 90, "length of the generated clip")
	noLive := fs.Bool("no-live", false, "skip the live checks")
	verbose := fs.Bool("v", false, "show node logs")
	_ = fs.Parse(args)
	if *out == "" {
		d, err := os.MkdirTemp("", "raytube-e2e-")
		if err != nil {
			return err
		}
		*out = d
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	root, err := os.MkdirTemp("", "raytube-e2e-data-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	logf := func(string, ...any) {}
	if *verbose {
		logf = log.Printf
	}
	t0 := time.Now()
	d, err := standalone.SetupDemo(ctx, standalone.DemoOptions{Root: root, MediaMTX: os.Getenv("RAYTUBE_MEDIAMTX"),
		NoLive: *noLive, Seconds: *seconds, Logf: logf, Progress: os.Stderr})
	if err != nil {
		return err
	}
	defer d.Close()
	r := &report{Results: map[string]any{}, dir: *out}
	r.set("setup_seconds", round(time.Since(t0).Seconds()))
	step := func(name string, f func() error) error {
		fmt.Fprintf(os.Stderr, "• %s… ", name)
		s := time.Now()
		if err := f(); err != nil {
			fmt.Fprintln(os.Stderr, "FAIL")
			r.Failed = name + ": " + err.Error()
			r.write()
			_ = b.screenshot(filepath.Join(*out, "failure.png"))
			if logs := b.consoleLogs(); logs != "" {
				_ = os.WriteFile(filepath.Join(*out, "console.log"), []byte(logs), 0o644)
			}
			return fmt.Errorf("%s: %w (report in %s)", name, err, *out)
		}
		fmt.Fprintf(os.Stderr, "ok (%.1f s)\n", time.Since(s).Seconds())
		r.Passed = append(r.Passed, name)
		return nil
	}

	if err := step("desktop: play, captions, renditions, Range, seek on the origin", func() error {
		return vodChecks(ctx, b, r, "desktop", d.WatchURL(d.Origin), 1280, 800, false, d.Origin.Public)
	}); err != nil {
		return err
	}
	phone, err := b.newTab()
	if err != nil {
		return err
	}
	if err := step("phone: play and seek the mirror's copy, no sideways scrolling", func() error {
		return vodChecks(ctx, phone, r, "phone", d.WatchURL(d.Mirror), 390, 844, true, d.Mirror.Public)
	}); err != nil {
		return err
	}
	if err := step("search and channel pages list the signed catalog", func() error {
		return catalogChecks(ctx, b, d)
	}); err != nil {
		return err
	}
	if err := step("studio: an upload survives a dropped connection and a reload, and can be cancelled", func() error { return uploadSurvives(ctx, b, d, root, r) }); err != nil {
		return err
	}
	if err := step("studio: publish, add captions, play in private Watch, save, follow and play publicly", func() error {
		return studioChecks(ctx, b, d, r, root)
	}); err != nil {
		return err
	}
	if d.Stream != "" {
		if err := liveChecks(ctx, b, phone, d, r, step); err != nil {
			return err
		}
	} else {
		r.set("live_skipped", fmt.Sprint(d.LiveErr))
	}
	phone.close()
	if err := step("a mirror that changed the files is refused and playback goes on from the creator's node", func() error {
		return changedMirror(ctx, b, d, filepath.Join(root, "mirror"), r)
	}); err != nil {
		return err
	}
	if err := step("origin goes down mid-playback: the player moves to the verified mirror", func() error {
		return failover(ctx, b, d, r)
	}); err != nil {
		return err
	}
	if err := step("mirror: replay the captioned Studio upload with origin offline", func() error { return mirroredUpload(ctx, b, d) }); err != nil {
		return err
	}
	r.write()
	fmt.Fprintf(os.Stderr, "\nAll %d checks passed. Report and screenshots in %s\n", len(r.Passed), *out)
	return nil
}

type report struct {
	Passed  []string       `json:"passed"`
	Failed  string         `json:"failed,omitempty"`
	Results map[string]any `json:"results"`
	dir     string
}

func (r *report) set(k string, v any) { r.Results[k] = v }
func (r *report) write() {
	b, _ := json.MarshalIndent(r, "", "  ")
	_ = os.WriteFile(filepath.Join(r.dir, "report.json"), b, 0o644)
	fmt.Println(string(b))
}

func round(f float64) float64 { return float64(int(f*100+0.5)) / 100 }

func js[T any](b *browser, expr string) (T, error) {
	var v T
	err := b.eval(expr, &v)
	return v, err
}

// waitPlaying waits until the page's player is playing and has passed `after` seconds.
func waitPlaying(ctx context.Context, b *browser, after float64, max time.Duration) error {
	return b.waitJS(ctx, fmt.Sprintf(`!!(RT.video && RT.state==="playing" && !RT.video.paused && RT.video.currentTime>%g && RT.video.readyState>=3)`, after), max)
}

const watchReady = `!!(window.RT && RT.page==="watch" && RT.video && RT.source)`

func vodChecks(ctx context.Context, b *browser, r *report, name, url string, w, h int, mobile bool, public string) error {
	if err := b.viewport(w, h, mobile); err != nil {
		return err
	}
	if err := b.call(b.session, "Page.bringToFront", nil, nil); err != nil { // a tab behind gets no touches
		return err
	}
	start := time.Now()
	if err := b.navigate(url); err != nil {
		return err
	}
	if err := b.waitJS(ctx, watchReady, 20*time.Second); err != nil {
		return err
	}
	// Nothing of the video may be fetched before somebody presses play.
	if n, _ := js[int](b, `performance.getEntriesByType("resource").filter(e=>/\.(ts|m3u8|mp4)(\?|$)/.test(e.name)).length`); n != 0 {
		return fmt.Errorf("%d media requests before play", n)
	}
	if err := tapPlay(b); err != nil {
		return err
	}
	if err := waitPlaying(ctx, b, 0.5, 30*time.Second); err != nil {
		return err
	}
	r.set(name+"_time_to_play_s", round(time.Since(start).Seconds()))
	if src, _ := js[string](b, `RT.source`); src != public {
		return fmt.Errorf("playing from %s, expected %s", src, public)
	}
	info, err := js[map[string]any](b, `(async()=>{
		const v=RT.video, dir=location.pathname.replace(/^\/w\/([^/]+)\/([^/]+)$/,"/c/$1/v/$2/");
		const m=await (await fetch(dir+"manifest.json")).json();
		const master=await (await fetch(dir+m.master)).text();
		const mp4=await fetch(dir+m.mp4,{headers:{Range:"bytes=1000-1999"}});
		const body=await mp4.arrayBuffer();
		return {renditions:(master.match(/#EXT-X-STREAM-INF/g)||[]).length, width:v.videoWidth, height:v.videoHeight,
			range:mp4.status, rangeBytes:body.byteLength, contentRange:mp4.headers.get("Content-Range")};
	})()`)
	if err != nil {
		return err
	}
	if n, _ := info["renditions"].(float64); n < 2 {
		return fmt.Errorf("master playlist has %v renditions", info["renditions"])
	}
	if info["range"] != 206.0 || info["rangeBytes"] != 1000.0 {
		return fmt.Errorf("Range request got %v with %v bytes", info["range"], info["rangeBytes"])
	}
	r.set(name+"_media", info)

	// Quality and speed, through the menus a person uses.
	if err := menu(ctx, b, "Playback settings", "Quality"); err != nil {
		return err
	}
	height, err := js[int](b, `(()=>{const o=[...document.querySelectorAll(".ui-choice button")].filter(x=>/^\d+p$/.test(x.querySelector(".ui-choice-label").textContent)).pop();const h=parseInt(o.textContent);o.click();return h})()`)
	if err != nil || height < 1 {
		return fmt.Errorf("select manual quality: height %d; %v", height, err)
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`Math.min(RT.video.videoHeight,RT.video.videoWidth)===%d`, height), 25*time.Second); err != nil {
		return fmt.Errorf("video did not switch to the chosen %dp: %w", height, err)
	}
	if err := menu(ctx, b, "Playback settings", "Quality", "Automatic"); err != nil {
		return err
	}
	if err := menu(ctx, b, "Playback settings", "Speed", "1.25×"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `RT.video.playbackRate===1.25`, 5*time.Second); err != nil {
		return fmt.Errorf("speed: %w", err)
	}

	// Captions show over the video, and the transcript reads another language on its own.
	if err := menu(ctx, b, "Playback settings", "Captions", "English"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `(()=>{const t=[...RT.video.textTracks].find(t=>t.language==="en");return t?.mode==="hidden"&&t.cues?.length>0})()`, 15*time.Second); err != nil {
		return fmt.Errorf("captions: %w", err)
	}
	cues, _ := js[float64](b, `[...RT.video.textTracks].find(t=>t.language==="en").cues.length`)
	r.set(name+"_caption_cues", cues)
	if err := menu(ctx, b, "More", "Transcript"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `document.querySelectorAll("#transcript button").length>1`, 15*time.Second); err != nil {
		return fmt.Errorf("transcript: %w", err)
	}
	if err := b.eval(`(()=>{const s=document.querySelector('[aria-label="Find in transcript"]');s.value="unlikely-no-caption-zyx";s.dispatchEvent(new Event("input"));if(document.querySelector("#transcript button"))throw Error("search did not filter");s.value="";s.dispatchEvent(new Event("input"));
		const l=document.querySelector('[aria-label="Transcript language"]');l.value=[...l.options].find(o=>o.textContent==="Español").value;l.dispatchEvent(new Event("change"))})()`, nil); err != nil {
		return fmt.Errorf("transcript search: %w", err)
	}
	if err := b.waitJS(ctx, `document.querySelector("#transcript").textContent.includes("Prueba de subtítulos.") && RT.player.track?.srclang==="en"`, 15*time.Second); err != nil {
		return fmt.Errorf("Spanish transcript with English captions unchanged: %w", err)
	}
	if err := b.eval(`document.querySelector("#transcript button").click()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `RT.video.currentTime<6 && document.querySelector(".p-caps").textContent.length>0`, 15*time.Second); err != nil {
		return fmt.Errorf("transcript seek with a caption on screen: %w", err)
	}

	dur, _ := js[float64](b, `RT.video.duration`)
	target := dur * 0.75
	s := time.Now()
	if err := b.eval(fmt.Sprintf(`RT.player.seekTo(%g)`, target), nil); err != nil {
		return err
	}
	if err := waitPlaying(ctx, b, target+0.3, 20*time.Second); err != nil {
		return fmt.Errorf("after seeking to %.0f s: %w", target, err)
	}
	r.set(name+"_seek_s", round(time.Since(s).Seconds()))
	if mobile {
		if err := fits(b); err != nil {
			return err
		}
		if w, _ := js[float64](b, `RT.video.getBoundingClientRect().width/innerWidth`); w < 0.9 {
			return fmt.Errorf("player fills only %.0f%% of the phone", w*100)
		}
		// A double tap at the right edge skips 10 seconds.
		if err := b.eval(`window.L=[];for(const t of ['touchstart','touchend','touchcancel','pointerdown','pointerup','click','dblclick'])addEventListener(t,e=>L.push(t+' '+(e.pointerType||'')+' '+e.target.className+' '+e.target.tagName),true);RT.player.seekTo(20)`, nil); err != nil {
			return err
		}
		time.Sleep(500 * time.Millisecond)
		if err := touchTap(b, `RT.video`, 0.9, 0.4, 2); err != nil {
			return err
		}
		if err := b.waitJS(ctx, `RT.video.currentTime>29`, 5*time.Second); err != nil {
			at, _ := js[string](b, `(()=>{const r=RT.video.getBoundingClientRect(),e=document.elementFromPoint(r.x+r.width*.9,r.y+r.height*.4);return JSON.stringify([r,e?.outerHTML.slice(0,200),RT.video.currentTime,L,document.visibilityState,scrollY,innerWidth,innerHeight])})()`)
			_ = b.screenshot(filepath.Join(r.dir, "failure-phone.png"))
			return fmt.Errorf("double tap to skip: %w; %s", err, at)
		}
	} else if err := keyboard(ctx, b); err != nil {
		return err
	}
	time.Sleep(time.Second)
	if err := b.screenshot(filepath.Join(r.dir, name+"-watch.png")); err != nil {
		return err
	}

	// Sharing at this moment opens there, paused, with the speed kept.
	if err := b.eval(`RT.video.pause();[...document.querySelectorAll(".w-act button")].find(x=>x.textContent==="Share").click()`, nil); err != nil {
		return err
	}
	link, err := js[string](b, `(()=>{const d=document.querySelector("dialog[open]"),at=d.querySelector("input[type=checkbox]");at.click();const f=d.querySelector('[aria-label="Link"]'),u=new URL(f.value);if(u.origin!==location.origin||u.pathname!==location.pathname||Number(u.searchParams.get("t"))!==Math.floor(RT.video.currentTime)||!d.querySelector(".qr path"))throw Error("unexpected share dialog: "+f.value);return f.value})()`)
	if err != nil {
		return fmt.Errorf("share at the current time: %w", err)
	}
	if err := b.navigate(link); err != nil {
		return err
	}
	if err := b.waitJS(ctx, watchReady+` && RT.video.paused && Math.abs(RT.player.start-Number(new URLSearchParams(location.search).get("t")))<0.5`, 20*time.Second); err != nil {
		return fmt.Errorf("open a shared moment without playing: %w", err)
	}
	if err := tapPlay(b); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `RT.video.playbackRate===1.25 && RT.video.currentTime>=Number(new URLSearchParams(location.search).get("t"))`, 20*time.Second); err != nil {
		return fmt.Errorf("shared moment and kept speed: %w", err)
	}
	return menu(ctx, b, "Playback settings", "Speed", "Normal")
}

// menu opens the control with this label and picks one option after another by its words.
func menu(ctx context.Context, b *browser, label string, picks ...string) error {
	if err := b.eval(fmt.Sprintf(`(()=>{const x=[...document.querySelectorAll('#main [aria-label=%q]')].find(x=>x.getClientRects().length||x.closest(".player"));if(!x)throw Error("no control");x.click()})()`, label), nil); err != nil {
		return fmt.Errorf("menu %s: %w", label, err)
	}
	for _, p := range picks {
		if err := b.waitJS(ctx, fmt.Sprintf(`[...document.querySelectorAll(".ui-choice .ui-choice-label")].some(x=>x.textContent===%q)`, p), 5*time.Second); err != nil {
			return fmt.Errorf("menu %s, %s: %w", label, p, err)
		}
		if err := b.eval(fmt.Sprintf(`[...document.querySelectorAll(".ui-choice .ui-choice-label")].find(x=>x.textContent===%q).closest("button").click()`, p), nil); err != nil {
			return err
		}
	}
	return b.waitJS(ctx, `true`, time.Second)
}

func fits(b *browser) error {
	over, _ := js[map[string]float64](b, `({scroll:document.documentElement.scrollWidth, width:innerWidth})`)
	if over["scroll"] > over["width"]+1 {
		return fmt.Errorf("page is %v px wide in a %v px screen", over["scroll"], over["width"])
	}
	return nil
}

func key(b *browser, k string, code int) error {
	for _, t := range []string{"keyDown", "keyUp"} {
		m := map[string]any{"type": t, "key": k, "windowsVirtualKeyCode": code}
		if t == "keyDown" && len(k) == 1 {
			m["text"] = k
		}
		if err := b.call(b.session, "Input.dispatchKeyEvent", m, nil); err != nil {
			return err
		}
	}
	return nil
}

func keyboard(ctx context.Context, b *browser) error {
	if err := b.eval(`document.activeElement?.blur()`, nil); err != nil {
		return err
	}
	for _, x := range []struct {
		k    string
		c    int
		want string
	}{{"k", 75, `RT.video.paused`}, {"3", 51, `Math.abs(RT.video.currentTime-RT.video.duration*0.3)<1.5`}, {"l", 76, `RT.video.currentTime>RT.video.duration*0.3+8`},
		{"m", 77, `RT.video.muted`}, {"m", 77, `!RT.video.muted`}, {"t", 84, `document.querySelector(".watch").hasAttribute("data-theater")`}, {"t", 84, `!document.querySelector(".watch").hasAttribute("data-theater")`}, {"k", 75, `!RT.video.paused`}} {
		if err := key(b, x.k, x.c); err != nil {
			return err
		}
		if err := b.waitJS(ctx, x.want, 8*time.Second); err != nil {
			return fmt.Errorf("key %s: %w", x.k, err)
		}
	}
	return nil
}

// touchTap taps an element like a finger, n times quickly.
func touchTap(b *browser, el string, fx, fy float64, n int) error {
	p, err := js[map[string]float64](b, fmt.Sprintf(`(()=>{const r=(%s).getBoundingClientRect(); return {x:r.x+r.width*%g, y:r.y+r.height*%g}})()`, el, fx, fy))
	if err != nil {
		return err
	}
	for range n {
		if err := b.call(b.session, "Input.dispatchTouchEvent", map[string]any{"type": "touchStart", "touchPoints": []map[string]float64{{"x": p["x"], "y": p["y"]}}}, nil); err != nil {
			return err
		}
		if err := b.call(b.session, "Input.dispatchTouchEvent", map[string]any{"type": "touchEnd", "touchPoints": []any{}}, nil); err != nil {
			return err
		}
		time.Sleep(80 * time.Millisecond)
	}
	return nil
}

// tapPlay taps the middle of the video, as a person would, and falls back to play() if the
// built-in controls ignore synthetic input.
func tapPlay(b *browser) error {
	rect, err := js[map[string]float64](b, `(()=>{const r=RT.video.getBoundingClientRect(); return {x:r.x+r.width/2, y:r.y+r.height/2}})()`)
	if err != nil {
		return err
	}
	for _, t := range []string{"mousePressed", "mouseReleased"} {
		if err := b.call(b.session, "Input.dispatchMouseEvent", map[string]any{"type": t, "x": rect["x"], "y": rect["y"], "button": "left", "clickCount": 1}, nil); err != nil {
			return err
		}
	}
	time.Sleep(500 * time.Millisecond)
	return b.eval(`RT.video.paused && RT.state!=="loading" ? (RT.player.play(),true) : true`, nil)
}

func studioChecks(ctx context.Context, b *browser, d *standalone.Demo, r *report, root string) error {
	// The public listener has no studio routes at all.
	for _, p := range []string{"/_sol/actions/raytube.status", "/api/upload", "/api/uploads", "/api/restore", "/api/studio-action/raytube.status"} {
		resp, err := http.Post(d.Origin.Public+p, "application/json", strings.NewReader("{}"))
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode < 400 {
			return fmt.Errorf("public listener answered %s with %d", p, resp.StatusCode)
		}
	}
	// Without the token the studio refuses.
	resp, err := http.Get(d.Origin.Studio + "/")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		return fmt.Errorf("studio without a token answered %d", resp.StatusCode)
	}
	if err := privateLibrary(ctx, b, d); err != nil {
		return err
	}
	clip := filepath.Join(root, "Uploaded in the studio.mp4")
	if err := standalone.MakeFixture(ctx, "ffmpeg", clip, 8); err != nil {
		return err
	}
	if err := b.viewport(1280, 800, false); err != nil {
		return err
	}
	if err := b.navigate(d.Origin.Studio + "/studio?token=" + d.Origin.Token); err != nil {
		return err
	}
	if err := b.waitJS(ctx, studioRow("Test pattern with a tone"), 20*time.Second); err != nil {
		return fmt.Errorf("video list: %w", err)
	}
	_ = b.screenshot(filepath.Join(r.dir, "studio-videos.png"))
	if err := b.eval(`location.hash="#/upload"`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!!document.querySelector("dialog[open] input[type=file]")`, 10*time.Second); err != nil {
		return err
	}
	if err := b.setFile("dialog[open] input[type=file]", clip); err != nil {
		return err
	}
	start := time.Now()
	if err := b.eval(`(()=>{const f=document.querySelector("dialog[open] form");f.querySelector("textarea").value="An 8 second clip uploaded through RayTube Studio by the browser test.";f.requestSubmit()})()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, strings.Replace(studioRow("Uploaded in the studio"), "true", `r.textContent.includes("Public")`, 1), 3*time.Minute); err != nil {
		return fmt.Errorf("upload never became ready: %w", err)
	}
	r.set("studio_upload_to_ready_s", round(time.Since(start).Seconds()))
	id, err := js[string](b, `[...document.querySelectorAll("[data-video]")].find(r=>r.textContent.includes("Uploaded in the studio")).dataset.video`)
	if err != nil {
		return err
	}
	href := d.Origin.Public + "/w/" + d.Channel + "/" + id
	if err := studioEditor(ctx, b, d, root, id); err != nil {
		return fmt.Errorf("Studio editor: %w", err)
	}
	if d.Stream != "" {
		if err := b.eval(`location.hash="#/live/`+d.Stream+`"`, nil); err != nil {
			return err
		}
		if err := b.waitJS(ctx, `(()=>{const v=document.querySelector(".stage-box video"); return !!v && v.readyState>=2 && document.querySelector(".ui-dl").textContent.includes("Watching")})()`, 40*time.Second); err != nil {
			return fmt.Errorf("control room: %w", err)
		}
		_ = b.screenshot(filepath.Join(r.dir, "studio-live.png"))
		if err := b.eval(`location.hash="#/live"`, nil); err != nil {
			return err
		}
		if err := b.waitJS(ctx, `!!document.querySelector("[data-stream]") && [...document.querySelectorAll("#main button")].some(x=>x.textContent==="New stream")`, 10*time.Second); err != nil {
			return err
		}
		if err := b.eval(`[...document.querySelectorAll("#main button")].find(x=>x.textContent==="New stream").click();(()=>{const f=document.querySelector("dialog[open] form"); f.querySelector("input").value="Made in the control room"; f.requestSubmit()})()`, nil); err != nil {
			return err
		}
		if err := b.waitJS(ctx, `[...document.querySelectorAll("dialog[open] input")].some(m=>m.value.includes("?key=")) && document.querySelector("#main h1")?.textContent==="Made in the control room"`, 15*time.Second); err != nil {
			return fmt.Errorf("new stream: %w", err)
		}
		// Never keep the disposable stream key in a picture.
		if err := b.eval(`document.querySelector("dialog[open]").close()`, nil); err != nil {
			return err
		}
	}
	if err := b.eval(`location.hash="#/node"`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `/Upload speed[^]*Privacy[^]*Backups/.test(document.querySelector("#main").textContent)`, 15*time.Second); err != nil {
		return fmt.Errorf("node page: %w", err)
	}
	_ = b.screenshot(filepath.Join(r.dir, "studio-node.png"))
	if err := b.viewport(390, 844, true); err != nil {
		return err
	}
	for _, p := range []string{"videos", "video/" + id, "video/" + id + "/edit", "live", "comments", "channels", "channel/" + d.Channel, "channel/" + d.Channel + "/mirrors", "network", "node", "backup", "reach", "setup"} {
		if err := b.eval(`location.hash="#/`+p+`"`, nil); err != nil {
			return err
		}
		if err := b.waitJS(ctx, `!document.querySelector("#main").hasAttribute("aria-busy")&&!!document.querySelector("#main h1")`, 10*time.Second); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		time.Sleep(150 * time.Millisecond)
		if err := fits(b); err != nil {
			return fmt.Errorf("studio %s on a phone: %w", p, err)
		}
	}
	_ = b.screenshot(filepath.Join(r.dir, "studio-phone.png"))
	// The studio upload plays on the public page.
	if err := b.viewport(1280, 800, false); err != nil {
		return err
	}
	if err := b.navigate(href); err != nil {
		return err
	}
	if err := b.waitJS(ctx, watchReady+` && document.querySelector("#main h1").textContent==="Uploaded in the studio" && document.body.textContent.includes("#fixture")`, 20*time.Second); err != nil {
		return err
	}
	if err := tapPlay(b); err != nil {
		return err
	}
	if err := waitPlaying(ctx, b, 1, 30*time.Second); err != nil {
		return err
	}
	if err := checkUploadedCue(ctx, b); err != nil {
		return fmt.Errorf("public caption: %w", err)
	}
	return nil
}

func studioRow(title string) string {
	return fmt.Sprintf(`[...document.querySelectorAll("[data-video]")].some(r=>r.textContent.includes(%q)&&true)`, title)
}

// privateLibrary is the owner watching inside Sol: the same pages, with a library kept on the node.
func privateLibrary(ctx context.Context, b *browser, d *standalone.Demo) error {
	if err := b.viewport(390, 844, true); err != nil {
		return err
	}
	// A list made by RayTube 0.1 in this browser is carried over.
	if err := b.navigate(d.Origin.Studio + "/favicon.svg?token=" + d.Origin.Token); err != nil {
		return err
	}
	if err := b.eval(fmt.Sprintf(`localStorage.setItem("raytube:playlists:v1",JSON.stringify([{id:"oldlistoldlist12",name:"From before",videos:[{ch:%q,id:%q,title:"Test pattern with a tone"}]}]))`, d.Channel, d.Video), nil); err != nil {
		return err
	}
	if err := b.navigate(d.Origin.Studio + "/"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `document.body.hasAttribute("data-sol-watch") && !!document.querySelector("#main a[href^='/w/']")`, 20*time.Second); err != nil {
		return fmt.Errorf("private Watch library: %w", err)
	}
	if err := b.eval(`document.querySelector("#main a[href^='/w/']").click()`, nil); err != nil {
		return err
	}
	if err := waitPlaying(ctx, b, 1, 30*time.Second); err != nil {
		return fmt.Errorf("private Watch playback starts from a tap on a card: %w", err)
	}
	// Sharing from the private page gives the public address.
	if err := b.eval(fmt.Sprintf(`(()=>{[...document.querySelectorAll(".w-act button")].find(x=>x.textContent==="Share").click();const d=document.querySelector("dialog[open]"),u=d.querySelector('[aria-label="Link"]').value;d.close();if(!u.startsWith(%q))throw Error("private origin in a shared link: "+u)})()`, d.Origin.Public+"/w/"), nil); err != nil {
		return err
	}
	if err := menuText(ctx, b, "Save", "Watch later"); err != nil {
		return err
	}
	// Another of the owner's devices: a browser with nothing saved gets the library from the node.
	time.Sleep(2500 * time.Millisecond)
	if err := b.eval(`localStorage.clear()`, nil); err != nil {
		return err
	}
	if err := b.navigate(d.Origin.Studio + "/watch-later"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`[...document.querySelectorAll("#main ol a")].some(a=>a.pathname.endsWith(%q)) || (window.again=(window.again||0)+1, again===8 && document.querySelector('[data-nav=library]').click(), false)`, "/"+d.Video), 3*time.Second); err != nil {
		// The list was drawn before the node answered; coming back shows it.
		if err := b.navigate(d.Origin.Studio + "/watch-later"); err != nil {
			return err
		}
		if err := b.waitJS(ctx, fmt.Sprintf(`[...document.querySelectorAll("#main ol a")].some(a=>a.pathname.endsWith(%q))`, "/"+d.Video), 10*time.Second); err != nil {
			return fmt.Errorf("library shared through the node: %w", err)
		}
	}
	if err := b.navigate(d.Origin.Studio + "/library/oldlistoldlist12"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `document.querySelector("#main h1")?.textContent==="From before" && document.querySelectorAll("#main ol li").length===1`, 10*time.Second); err != nil {
		return fmt.Errorf("playlist from the old version: %w", err)
	}
	// A playlist file holds public IDs only, and comes back without repeats or unknown videos.
	if err := b.eval(`(()=>{const make=URL.createObjectURL;URL.createObjectURL=(x)=>{x.text().then(t=>window.transfer=t);return make.call(URL,x)};HTMLAnchorElement.prototype.click=function(){}})()`, nil); err != nil {
		return err
	}
	if err := menu(ctx, b, "Playlist options", "Save as a file"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `(()=>{if(!window.transfer)return false;const v=JSON.parse(transfer);return v.version===1&&v.videos.length===1&&Object.keys(v.videos[0]).sort().join()==="ch,id"&&!transfer.includes("From before")})()`, 10*time.Second); err != nil {
		return fmt.Errorf("playlist file: %w", err)
	}
	raw, err := js[string](b, `transfer`)
	if err != nil {
		return err
	}
	if err := b.navigate(d.Origin.Studio + "/playlists"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!!document.querySelector('#main input[type="file"]')`, 10*time.Second); err != nil {
		return err
	}
	if err := b.eval(fmt.Sprintf(`(()=>{const p=JSON.parse(%q);p.videos.push(p.videos[0],{ch:p.videos[0].ch,id:"aaaaaaaaaaaaaaaa"});const i=document.querySelector('#main input[type="file"]'),dt=new DataTransfer();dt.items.add(new File([JSON.stringify(p)],"Restored playlist.json"));i.files=dt.files;i.dispatchEvent(new Event("change"))})()`, raw), nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `document.querySelector("#main h1")?.textContent==="Restored playlist" && document.querySelectorAll("#main ol li").length===1`, 12*time.Second); err != nil {
		return fmt.Errorf("playlist file round trip: %w", err)
	}
	return nil
}

func menuText(ctx context.Context, b *browser, text string, picks ...string) error {
	if err := b.eval(fmt.Sprintf(`(()=>{const x=[...document.querySelectorAll("#main button")].find(x=>x.textContent===%q);x.setAttribute("aria-label",x.textContent)})()`, text), nil); err != nil {
		return err
	}
	return menu(ctx, b, text, picks...)
}

func catalogChecks(ctx context.Context, b *browser, d *standalone.Demo) error {
	// Search on the mirror finds the video through the followed, signed catalog.
	if err := b.navigate(d.Mirror.Public + "/"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!!document.querySelector("form.search input") && !!document.querySelector("#main .vcard")`, 15*time.Second); err != nil {
		return err
	}
	if err := b.eval(`(()=>{const f=document.querySelector("form.search");f.q.value="tone";f.requestSubmit()})()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`location.search==="?q=tone" && [...document.querySelectorAll("#main .vcard a")].some(a=>a.href.includes(%q))`, d.Video), 15*time.Second); err != nil {
		return fmt.Errorf("search: %w", err)
	}
	// Following is kept in this browser, and Back returns without a reload.
	if err := b.eval(`window.kept=1;document.querySelector(".vcard-who").click()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`location.pathname===%q && document.querySelector("#main h1")?.textContent==="RayTube Demo" && !!document.querySelector("#main .follow")`, "/c/"+d.Channel), 15*time.Second); err != nil {
		return fmt.Errorf("channel page: %w", err)
	}
	if err := b.eval(`document.querySelector("#main .follow").click();history.back()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `window.kept===1 && location.search==="?q=tone" && document.querySelector("#main h1").textContent.includes("tone")`, 10*time.Second); err != nil {
		return fmt.Errorf("back: %w", err)
	}
	if err := b.navigate(d.Mirror.Public + "/subscriptions"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`[...document.querySelectorAll("#main a")].some(a=>a.pathname === %q) && [...document.querySelectorAll("#main .vcard a")].some(a=>a.href.includes(%q))`, "/c/"+d.Channel, d.Video), 10*time.Second); err != nil {
		return fmt.Errorf("followed channel and its feed: %w", err)
	}
	if err := b.eval(`[...document.querySelectorAll("#main button")].find(x=>x.textContent==="Manage").click();[...document.querySelectorAll("dialog[open] button")].find(x=>x.textContent==="Unfollow").click();document.querySelector("dialog[open]").close()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `document.querySelector("#main").textContent.includes("You don't follow anyone yet")`, 10*time.Second); err != nil {
		return err
	}
	// A followed channel that this node doesn't know is read from its own node.
	other, err := d.Mirror.App.CreateChannel("elsewhere", "Elsewhere", "Only on the mirror.")
	if err != nil {
		return err
	}
	if err := b.navigate(d.Origin.Public + "/search?q=" + d.Mirror.Public + "/c/" + other.ID); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `(()=>{const f=document.querySelector("dialog[open] .follow");if(!f)return false;f.click();return document.querySelector("dialog[open]").textContent.includes("signature is good")})()`, 15*time.Second); err != nil {
		return fmt.Errorf("look up a channel on another node: %w", err)
	}
	if err := b.navigate(d.Origin.Public + "/c/" + other.ID); err != nil {
		return err
	}
	return b.waitJS(ctx, `document.querySelector("#main h1")?.textContent==="Elsewhere"`, 10*time.Second)
}

func liveChecks(ctx context.Context, b, phone *browser, d *standalone.Demo, r *report, step func(string, func() error) error) error {
	if err := step("live: the live page plays the stream", func() error {
		if err := b.viewport(1280, 800, false); err != nil {
			return err
		}
		start := time.Now()
		if err := b.navigate(d.LiveURL()); err != nil {
			return err
		}
		if err := b.waitJS(ctx, `!!(window.RT && RT.page==="live" && RT.video)`, 20*time.Second); err != nil {
			return err
		}
		if err := b.waitJS(ctx, `RT.state==="live" && !RT.video.paused && RT.video.currentTime>1 && RT.video.readyState>=3`, 60*time.Second); err != nil {
			return err
		}
		r.set("live_time_to_play_s", round(time.Since(start).Seconds()))
		// Latency, sampled over 10 s: behind the playlist's live edge (hls.js), and behind the
		// server's ingest clock (EXT-X-PROGRAM-DATE-TIME: segmenting and delivery, not the encoder).
		var edge, wall []float64
		for i := 0; i < 10; i++ {
			time.Sleep(time.Second)
			m, err := js[map[string]float64](b, `({edge: RT.hls && RT.hls.latency!=null ? RT.hls.latency : -1, wall: RT.hls && RT.hls.playingDate ? (Date.now()-RT.hls.playingDate.getTime())/1000 : -1})`)
			if err == nil {
				if m["edge"] >= 0 {
					edge = append(edge, m["edge"])
				}
				if m["wall"] >= 0 {
					wall = append(wall, m["wall"])
				}
			}
		}
		r.set("live_latency_behind_edge_s", stats(edge))
		r.set("live_latency_behind_ingest_s", stats(wall))
		r.set("live_resources", resources(10*time.Second))
		return b.screenshot(filepath.Join(r.dir, "desktop-live.png"))
	}); err != nil {
		return err
	}

	if err := step("live chat: two browsers register, post and see each other, on desktop and phone", func() error {
		// The phone tab uses another host name for the same node, so it has its own storage and
		// its own chat identity, like a second device.
		if err := phone.viewport(390, 844, true); err != nil {
			return err
		}
		if err := phone.navigate(strings.Replace(d.LiveURL(), "127.0.0.1", "localhost", 1)); err != nil {
			return err
		}
		if err := phone.waitJS(ctx, `!!(window.RT && RT.page==="live" && document.querySelector(".chat form"))`, 20*time.Second); err != nil {
			return err
		}
		s := time.Now()
		if err := chatSay(b, "alice", "hello from the desktop"); err != nil {
			return err
		}
		if err := b.waitJS(ctx, `[...document.querySelectorAll(".chat .msg")].some(m=>m.textContent.includes("hello from the desktop"))`, 60*time.Second); err != nil {
			return fmt.Errorf("own message: %w", err)
		}
		r.set("chat_first_post_s", round(time.Since(s).Seconds()))
		// Check slow mode immediately, before the other viewer spends time
		// registering a name and solving the challenge in a background tab.
		if err := chatSay(b, "", "too fast"); err != nil {
			return err
		}
		if err := b.waitJS(ctx, `[...document.querySelectorAll(".chat .msg.sys")].some(m=>/slow|wait|second/i.test(m.textContent))`, 10*time.Second); err != nil {
			return fmt.Errorf("slow mode: %w", err)
		}
		if err := phone.waitJS(ctx, `[...document.querySelectorAll(".chat .msg")].some(m=>m.textContent.includes("alice hello from the desktop"))`, 15*time.Second); err != nil {
			return fmt.Errorf("phone did not see it: %w", err)
		}
		if err := chatSay(phone, "bob", "hi from the phone"); err != nil {
			return err
		}
		if err := b.waitJS(ctx, `[...document.querySelectorAll(".chat .msg")].some(m=>m.textContent.includes("bob hi from the phone"))`, 60*time.Second); err != nil {
			return fmt.Errorf("desktop did not see the reply: %w", err)
		}
		lay, err := js[map[string]float64](phone, `(()=>{const p=document.querySelector(".player").getBoundingClientRect(), c=document.querySelector(".chat").getBoundingClientRect();
			return {scroll:document.documentElement.scrollWidth, width:innerWidth, chatTop:c.top, playerBottom:p.bottom}})()`)
		if err != nil {
			return err
		}
		if lay["scroll"] > lay["width"]+1 || lay["chatTop"] < lay["playerBottom"]-1 {
			return fmt.Errorf("phone layout: %v", lay)
		}
		_ = phone.screenshot(filepath.Join(r.dir, "phone-live-chat.png"))
		return b.screenshot(filepath.Join(r.dir, "desktop-live-chat.png"))
	}); err != nil {
		return err
	}

	if err := step("live: the publisher drops, viewers see reconnecting, then live again", func() error {
		d.StopPublisher()
		s := time.Now()
		if err := b.waitJS(ctx, `RT.state==="reconnecting"`, 30*time.Second); err != nil {
			return err
		}
		r.set("live_drop_shown_s", round(time.Since(s).Seconds()))
		_ = b.screenshot(filepath.Join(r.dir, "desktop-live-reconnecting.png"))
		time.Sleep(5 * time.Second)
		s = time.Now()
		if err := d.StartPublisher(ctx); err != nil {
			return err
		}
		if err := b.waitJS(ctx, `RT.state==="live"`, 60*time.Second); err != nil {
			return err
		}
		r.set("live_back_live_s", round(time.Since(s).Seconds()))
		t, _ := js[float64](b, `RT.video.currentTime`)
		if err := b.waitJS(ctx, fmt.Sprintf(`!RT.video.paused && RT.video.currentTime>%g+2 && RT.video.readyState>=3`, t), 60*time.Second); err != nil {
			return fmt.Errorf("video did not resume: %w", err)
		}
		r.set("live_playing_again_s", round(time.Since(s).Seconds()))
		for _, x := range d.Origin.App.Streams("", "") {
			if x.ID == d.Stream {
				r.set("live_reconnects_counted", x.Health.Reconnects)
			}
		}
		return nil
	}); err != nil {
		return err
	}

	return step("live: the creator ends the stream and its replay plays", func() error {
		time.Sleep(4 * time.Second)
		if _, err := d.Origin.App.StopStream(d.Stream); err != nil {
			return err
		}
		d.StopPublisher()
		if err := b.waitJS(ctx, `RT.state==="ended"`, 20*time.Second); err != nil {
			return err
		}
		s := time.Now()
		if err := b.waitJS(ctx, `!!document.querySelector("a.replay")`, 5*time.Minute); err != nil {
			return err
		}
		r.set("replay_ready_s", round(time.Since(s).Seconds()))
		href, _ := js[string](b, `document.querySelector("a.replay").href`)
		if err := b.navigate(href); err != nil {
			return err
		}
		if err := b.waitJS(ctx, watchReady, 20*time.Second); err != nil {
			return err
		}
		if err := tapPlay(b); err != nil {
			return err
		}
		if err := waitPlaying(ctx, b, 1, 30*time.Second); err != nil {
			return err
		}
		dur, _ := js[float64](b, `RT.video.duration`)
		r.set("replay_duration_s", round(dur))
		return nil
	})
}

// chatSay writes in the chat like a person, picking a name when the page asks for one.
func chatSay(b *browser, name, text string) error {
	q, _ := json.Marshal(text)
	n, _ := json.Marshal(name)
	return b.eval(`(async()=>{const f=document.querySelector(".chat form"); f.querySelector("input").value=`+string(q)+`; f.requestSubmit();
		await new Promise(r=>setTimeout(r,300)); const p=document.querySelector("#pick-form"); if(p){p.querySelector("input").value=`+string(n)+`; p.requestSubmit()} return true})()`, nil)
}

// changedMirror flips one byte in every segment the mirror holds. The page is opened on the
// mirror itself, so only the check in the player can catch it.
func changedMirror(ctx context.Context, b *browser, d *standalone.Demo, data string, r *report) error {
	if err := b.call(b.session, "Network.setCacheDisabled", map[string]bool{"cacheDisabled": true}, nil); err != nil {
		return err
	}
	defer func() {
		_ = b.call(b.session, "Network.setCacheDisabled", map[string]bool{"cacheDisabled": false}, nil)
	}()
	was := map[string][]byte{}
	defer func() { // the next checks need the mirror's real files
		for p, c := range was {
			_ = os.WriteFile(p, c, 0o600)
		}
	}()
	err := filepath.WalkDir(filepath.Join(data, "mirror", d.Channel, d.Video), func(p string, e os.DirEntry, err error) error {
		if err != nil || filepath.Ext(p) != ".ts" {
			return err
		}
		c, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		was[p] = c
		c = bytes.Clone(c)
		c[len(c)/2] ^= 0xff
		return os.WriteFile(p, c, 0o600)
	})
	if err != nil {
		return err
	}
	if len(was) == 0 {
		return fmt.Errorf("found no segments on the mirror")
	}
	r.set("changed_segments", len(was))
	if err := b.viewport(1280, 800, false); err != nil {
		return err
	}
	if err := b.navigate(d.WatchURL(d.Mirror) + "?t=1"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, watchReady, 20*time.Second); err != nil {
		return err
	}
	if err := tapPlay(b); err != nil {
		return err
	}
	if err := waitPlaying(ctx, b, 3, 30*time.Second); err != nil {
		return err
	}
	good, _ := json.Marshal(d.Origin.Public)
	bad, _ := json.Marshal(d.Mirror.Public)
	return b.waitJS(ctx, `RT.source===`+string(good)+` && RT.player.bad===`+string(bad), 5*time.Second)
}

func failover(ctx context.Context, b *browser, d *standalone.Demo, r *report) error {
	// Earlier scenarios can warm Chromium's HTTP cache. Keep the media
	// buffer intact, but require this scenario to fetch from the network.
	if err := b.call(b.session, "Network.setCacheDisabled", map[string]bool{"cacheDisabled": true}, nil); err != nil {
		return err
	}
	defer func() {
		_ = b.call(b.session, "Network.setCacheDisabled", map[string]bool{"cacheDisabled": false}, nil)
	}()
	r.set("failover_http_cache_disabled", true)
	if err := b.viewport(1280, 800, false); err != nil {
		return err
	}
	// From the first second: the page would otherwise go on where the first check stopped.
	if err := b.navigate(d.WatchURL(d.Origin) + "?t=1"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, watchReady, 20*time.Second); err != nil {
		return err
	}
	if err := tapPlay(b); err != nil {
		return err
	}
	if err := waitPlaying(ctx, b, 1, 30*time.Second); err != nil {
		return err
	}
	d.StopOrigin()
	// Seek past what is buffered, so the player needs segments the origin can no longer serve.
	pos, err := js[map[string]float64](b, `(()=>{const v=RT.video, b=v.buffered; return {dur:v.duration, end:b.length?b.end(b.length-1):0}})()`)
	if err != nil {
		return err
	}
	r.set("failover_buffer", pos)
	if err := b.eval(`(()=>{const v=RT.video,start=performance.now(),events=[];window.failoverEvents=events;for(const type of ["seeking","seeked","waiting","stalled","play","playing","pause"])v.addEventListener(type,()=>{if(events.length<24)events.push({type,ms:Math.round(performance.now()-start),time:v.currentTime,ready:v.readyState,source:RT.source})})})()`, nil); err != nil {
		return err
	}
	target := pos["end"] + 3
	if target > pos["dur"]-4 {
		return fmt.Errorf("the whole %.0f s clip is already buffered; use a longer --clip-seconds", pos["dur"])
	}
	s := time.Now()
	if err := b.eval(fmt.Sprintf(`RT.video.currentTime=%g`, target), nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`RT.failovers>=1 && RT.source===%q && RT.state==="playing" && RT.video.currentTime>%g`, d.Mirror.Public, target), 60*time.Second); err != nil {
		st, _ := js[map[string]any](b, `({failovers:RT.failovers, source:RT.source, state:RT.state, error:RT.error, t:RT.video.currentTime})`)
		dbg, _ := js[string](b, `(async()=>{const u=RT.error.split("refused: ")[1];if(!u)return "";const h=async c=>{const r=await fetch(u,{cache:c}),d=await r.arrayBuffer();return [r.status,d.byteLength,r.headers.get("content-length"),[...new Uint8Array(await crypto.subtle.digest("SHA-256",d))].map(x=>x.toString(16).padStart(2,"0")).join("").slice(0,12)].join(" ")};return [await h("no-store"),await h("default"),RT.player.digestOf(u)].join(" | ")})()`)
		return fmt.Errorf("%w (player: %v) %s", err, st, dbg)
	}
	events, _ := js[[]map[string]any](b, `window.failoverEvents`)
	r.set("failover_events", events)
	// Separate the wall-clock recovery from the interruption the viewer
	// sees. A transient seek wait can be followed by more cached playback.
	var waiting, mirrored float64 = -1, -1
	for _, e := range events {
		ms, ok := e["ms"].(float64)
		if !ok {
			continue
		}
		if e["type"] == "waiting" && e["source"] == d.Origin.Public {
			waiting = ms
		}
		if e["type"] == "playing" && e["source"] == d.Mirror.Public && waiting >= 0 {
			mirrored = ms
			break
		}
	}
	if mirrored >= waiting && waiting >= 0 {
		r.set("failover_seek_to_origin_wait_s", round(waiting/1000))
		r.set("failover_origin_wait_to_mirror_playing_s", round((mirrored-waiting)/1000))
	}
	r.set("failover_s", round(time.Since(s).Seconds()))
	return b.screenshot(filepath.Join(r.dir, "desktop-failover.png"))
}

func stats(xs []float64) map[string]float64 {
	if len(xs) == 0 {
		return nil
	}
	mn, mx, sum := xs[0], xs[0], 0.0
	for _, x := range xs {
		mn, mx, sum = min(mn, x), max(mx, x), sum+x
	}
	return map[string]float64{"min": round(mn), "mean": round(sum / float64(len(xs))), "max": round(mx), "samples": float64(len(xs))}
}

// resources measures CPU (percent of one core) and resident memory of the live media
// processes over a window: mediamtx, and the FFmpeg that stands in for OBS.
func resources(window time.Duration) map[string]any {
	type sample struct{ cpu, rss float64 }
	read := func() map[string]sample {
		out := map[string]sample{}
		ents, _ := os.ReadDir("/proc")
		for _, e := range ents {
			if _, err := strconv.Atoi(e.Name()); err != nil {
				continue
			}
			comm, _ := os.ReadFile("/proc/" + e.Name() + "/comm")
			name := strings.TrimSpace(string(comm))
			if name != "mediamtx" && name != "ffmpeg" {
				continue
			}
			stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
			if err != nil {
				continue
			}
			f := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+2:]))
			if len(f) < 22 {
				continue
			}
			ut, _ := strconv.ParseFloat(f[11], 64)
			st, _ := strconv.ParseFloat(f[12], 64)
			rss, _ := strconv.ParseFloat(f[21], 64)
			s := out[name]
			s.cpu += (ut + st) / 100 // clock ticks, 100 a second on Linux
			s.rss += rss * float64(os.Getpagesize()) / (1 << 20)
			out[name] = s
		}
		return out
	}
	a := read()
	time.Sleep(window)
	z := read()
	res := map[string]any{}
	for name, s := range z {
		res[name] = map[string]float64{"cpu_percent": round((s.cpu - a[name].cpu) / window.Seconds() * 100), "rss_mb": round(s.rss)}
	}
	return res
}
