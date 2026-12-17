package main

import (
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
	if err := step("studio: cancel a partial upload without queueing", func() error { return cancelUpload(ctx, b, d, root, r) }); err != nil {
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
	start := time.Now()
	if err := b.navigate(url); err != nil {
		return err
	}
	if err := b.waitJS(ctx, watchReady, 20*time.Second); err != nil {
		return err
	}
	if err := b.eval(`(()=>{const speed=document.querySelector('[aria-label="Playback speed"]');speed.value="1.25";speed.dispatchEvent(new Event("change",{bubbles:true}))})()`, nil); err != nil {
		return err
	}
	if err := b.navigate(url); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `RT.video?.playbackRate===1.25 && document.querySelector('[aria-label="Playback speed"]').value==="1.25"`, 15*time.Second); err != nil {
		return fmt.Errorf("keyboard-accessible playback speed persists on reload: %w", err)
	}
	if err := b.eval(`(()=>{const speed=document.querySelector('[aria-label="Playback speed"]');speed.value="1";speed.dispatchEvent(new Event("change",{bubbles:true}))})()`, nil); err != nil {
		return err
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
	if err := b.waitJS(ctx, `document.querySelector('[aria-label="Video quality"]')?.options.length>2`, 10*time.Second); err != nil {
		return fmt.Errorf("manual quality options: %w", err)
	}
	height, err := js[int](b, `(()=>{const q=document.querySelector('[aria-label="Video quality"]');q.value=q.options[1].value;q.dispatchEvent(new Event("change",{bubbles:true}));return Number(q.value)})()`)
	if err != nil || height < 1 {
		return fmt.Errorf("select manual quality: height %d; %v", height, err)
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`RT.video.videoHeight===%d`, height), 20*time.Second); err != nil {
		return fmt.Errorf("video did not switch to selected %dp rendition: %w", height, err)
	}
	if err := b.eval(`(()=>{const q=document.querySelector('[aria-label="Video quality"]');q.value="0";q.dispatchEvent(new Event("change",{bubbles:true}))})()`, nil); err != nil {
		return err
	}
	r.set(name+"_media", info)
	if err := b.waitJS(ctx, `(()=>{const t=RT.video.textTracks[0]; if(!t) return false; if(t.mode!=="showing") t.mode="showing"; return !!(t.cues&&t.cues.length>0)})()`, 15*time.Second); err != nil {
		return fmt.Errorf("captions: %w", err)
	}
	cues, _ := js[float64](b, `RT.video.textTracks[0].cues.length`)
	r.set(name+"_caption_cues", cues)
	if err := b.eval(`[...document.querySelectorAll("summary")].find(x=>x.textContent==="Caption transcript").click()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!!document.querySelector('details[open] ol button[aria-label^="Seek to"]')`, 15*time.Second); err != nil {
		return fmt.Errorf("parsed caption transcript: %w", err)
	}
	if err := b.eval(`(()=>{const s=document.querySelector('[aria-label="Search transcript"]');s.value="unlikely-no-caption-zyx";s.dispatchEvent(new Event("input"));if(document.querySelector('details[open] ol button'))throw Error("search did not filter");s.value="";s.dispatchEvent(new Event("input"));document.querySelector('details[open] ol button').click()})()`, nil); err != nil {
		return fmt.Errorf("transcript search or seek: %w", err)
	}
	if err := b.eval(`(()=>{const l=document.querySelector('[aria-label="Transcript language"]');l.value="es";l.dispatchEvent(new Event("change"))})()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `document.querySelector('details[open] ol')?.textContent.includes("Prueba de subtítulos.") && [...RT.video.textTracks].some(t=>t.language==="en" && t.mode==="showing")`, 15*time.Second); err != nil {
		return fmt.Errorf("Spanish transcript with English playback captions unchanged: %w", err)
	}
	if err := b.eval(`(()=>{const l=document.querySelector('[aria-label="Transcript language"]');l.value="en";l.dispatchEvent(new Event("change"))})()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `document.querySelector('details[open] ol button') && !document.querySelector('details[open] ol').textContent.includes("Prueba de subtítulos.") && [...RT.video.textTracks].some(t=>t.language==="es" && t.mode==="disabled")`, 5*time.Second); err != nil {
		return fmt.Errorf("switching off Spanish transcript: %w", err)
	}
	dur, _ := js[float64](b, `RT.video.duration`)
	target := dur * 0.75
	s := time.Now()
	if err := b.eval(fmt.Sprintf(`RT.video.currentTime=%g`, target), nil); err != nil {
		return err
	}
	if err := waitPlaying(ctx, b, target+0.3, 20*time.Second); err != nil {
		return fmt.Errorf("after seeking to %.0f s: %w", target, err)
	}
	r.set(name+"_seek_s", round(time.Since(s).Seconds()))
	if mobile {
		over, _ := js[map[string]float64](b, `({scroll:document.documentElement.scrollWidth, width:innerWidth, player:RT.video.getBoundingClientRect().width})`)
		if over["scroll"] > over["width"]+1 {
			return fmt.Errorf("page is %v px wide in a %v px screen", over["scroll"], over["width"])
		}
		if over["player"] < over["width"]*0.9 {
			return fmt.Errorf("player is only %v px wide on a %v px screen", over["player"], over["width"])
		}
	}
	time.Sleep(time.Second) // let a caption cue show for the screenshot
	if err := b.screenshot(filepath.Join(r.dir, name+"-watch.png")); err != nil {
		return err
	}
	link, err := js[string](b, `(()=>{const f=document.querySelector('[aria-label="Watch link"]'),d=f.closest("details"),at=d.querySelector('[aria-label="Start at current time"]');d.open=true;at.checked=true;at.dispatchEvent(new Event("change"));const u=new URL(f.value);if(u.origin!==location.origin || u.pathname!==location.pathname || Number(u.searchParams.get("t"))!==Math.floor(RT.video.currentTime))throw Error("unexpected share URL");return f.value})()`)
	if err != nil {
		return fmt.Errorf("generate hosted watch link at current time: %w", err)
	}
	if err := b.navigate(link); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `RT.video?.paused && Number.isFinite(RT.video.duration) && !RT.video.seeking && Math.abs(RT.video.currentTime-Number(new URLSearchParams(location.search).get("t")))<0.3`, 20*time.Second); err != nil {
		return fmt.Errorf("open shared timestamp without autoplay: %w", err)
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
	return b.eval(`RT.video.paused ? RT.video.play().then(()=>true) : true`, nil)
}

func studioChecks(ctx context.Context, b *browser, d *standalone.Demo, r *report, root string) error {
	// The public listener has no studio routes at all.
	for _, p := range []string{"/_sol/actions/raytube.status", "/api/upload"} {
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
	if err := b.viewport(390, 844, true); err != nil {
		return err
	}
	if err := b.navigate(d.Origin.Studio + "/?token=" + d.Origin.Token); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `document.body.hasAttribute("data-sol-watch") && !!document.querySelector("main a.card[href^='/w/']")`, 20*time.Second); err != nil {
		return fmt.Errorf("private Watch library: %w", err)
	}
	if err := b.eval(`document.querySelector("main a.card[href^='/w/']").click()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, watchReady, 20*time.Second); err != nil {
		return fmt.Errorf("private Watch player: %w", err)
	}
	if err := b.eval(`if(document.querySelector('[aria-label="Watch link"]'))throw Error("private Sol origin exposed through sharing")`, nil); err != nil {
		return err
	}
	if err := tapPlay(b); err != nil {
		return err
	}
	if err := waitPlaying(ctx, b, 1, 30*time.Second); err != nil {
		return fmt.Errorf("private Watch playback: %w", err)
	}
	if err := b.eval(`document.querySelector("main button[aria-pressed=false]").click()`, nil); err != nil {
		return fmt.Errorf("save private Watch video: %w", err)
	}
	if err := b.navigate(d.Origin.Studio + "/watch-later"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`[...document.querySelectorAll("main ol a")].some(a=>a.pathname.endsWith(%q))`, "/"+d.Video), 10*time.Second); err != nil {
		return fmt.Errorf("private Watch later playlist: %w", err)
	}
	watchURL := d.Origin.Studio + "/w/" + d.Channel + "/" + d.Video
	if err := b.navigate(d.Origin.Studio + "/playlists"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!!document.querySelector('input[aria-label="Playlist name"]')`, 10*time.Second); err != nil {
		return fmt.Errorf("private playlist creation form: %w", err)
	}
	if err := b.eval(`(()=>{const i=document.querySelector('input[aria-label="Playlist name"]');i.value="Fixture playlist";i.form.requestSubmit()})()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `location.search.startsWith("?list=") && document.querySelector("main h1")?.textContent==="Fixture playlist"`, 10*time.Second); err != nil {
		return fmt.Errorf("private named playlist creation: %w", err)
	}
	playlistURL, err := js[string](b, `location.href`)
	if err != nil {
		return err
	}
	if err := b.navigate(watchURL); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!!document.querySelector('select[aria-label="Add to playlist"]')`, 10*time.Second); err != nil {
		return fmt.Errorf("private Watch named-playlist control: %w", err)
	}
	if err := b.eval(`document.querySelector('select[aria-label="Add to playlist"]').form.requestSubmit()`, nil); err != nil {
		return err
	}
	if err := b.navigate(playlistURL); err != nil {
		return err
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`[...document.querySelectorAll("main ol a")].some(a=>a.pathname.endsWith(%q))`, "/"+d.Video), 10*time.Second); err != nil {
		return fmt.Errorf("private named playlist retained video: %w", err)
	}
	if err := b.eval(`(()=>{const rows=JSON.parse(localStorage.getItem("raytube:playlists:v1"));const row=rows.find(r=>r.name==="Fixture playlist");row.videos.push({ch:row.videos[0].ch,id:"aaaaaaaaaaaaaaaa",title:"Unpublished sentinel"});localStorage.setItem("raytube:playlists:v1",JSON.stringify(rows));const make=URL.createObjectURL;URL.createObjectURL=(blob)=>{blob.text().then(text=>window.playlistTransfer=text);return make.call(URL,blob)};const click=HTMLAnchorElement.prototype.click;HTMLAnchorElement.prototype.click=function(){if(this.download!=="raytube-playlist.json")click.call(this)};[...document.querySelectorAll("button")].find(x=>x.textContent==="Export public videos").click()})()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `(()=>{const raw=window.playlistTransfer;if(!raw)return false;const v=JSON.parse(raw);return v.version===1&&v.videos.length===1&&Object.keys(v.videos[0]).sort().join(",")==="ch,id"&&!raw.includes("Fixture playlist")&&!raw.includes("Unpublished sentinel")})()`, 12*time.Second); err != nil {
		return fmt.Errorf("playlist export must only contain public IDs: %w", err)
	}
	rawTransfer, err := js[string](b, `window.playlistTransfer`)
	if err != nil {
		return err
	}
	if err := b.navigate(d.Origin.Studio + "/playlists"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!!document.querySelector('input[type="file"]')`, 10*time.Second); err != nil {
		return err
	}
	if err := b.eval(fmt.Sprintf(`(()=>{const payload=JSON.parse(%q);payload.videos.push(payload.videos[0],{ch:payload.videos[0].ch,id:"aaaaaaaaaaaaaaaa"});const input=document.querySelector('input[type="file"]');const dt=new DataTransfer();dt.items.add(new File([JSON.stringify(payload)],"playlist.json"));input.files=dt.files;document.querySelector('[aria-label="Imported playlist name"]').value="Restored playlist";input.form.requestSubmit()})()`, rawTransfer), nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `document.querySelector("main h1")?.textContent==="Restored playlist" && document.querySelectorAll("main ol a").length===1`, 12*time.Second); err != nil {
		return fmt.Errorf("playlist import round trip and deduplication: %w", err)
	}
	clip := filepath.Join(root, "studio-upload.mp4")
	if err := standalone.MakeFixture(ctx, "ffmpeg", clip, 8); err != nil {
		return err
	}
	if err := b.viewport(1280, 800, false); err != nil {
		return err
	}
	if err := b.navigate(d.Origin.Studio + "/studio?token=" + d.Origin.Token); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `[...document.querySelectorAll(".vrow .t")].some(t=>t.textContent==="Test pattern with a tone")`, 20*time.Second); err != nil {
		return fmt.Errorf("video list: %w", err)
	}
	_ = b.screenshot(filepath.Join(r.dir, "studio-videos.png"))
	if err := b.eval(`location.hash="#upload"`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `!!document.querySelector("form input[type=file]")`, 10*time.Second); err != nil {
		return err
	}
	if err := b.setFile("form input[type=file]", clip); err != nil {
		return err
	}
	start := time.Now()
	if err := b.eval(`(()=>{const f=document.querySelector("main form"); f.querySelector("input[placeholder=Title]").value="Uploaded in the studio";
		f.querySelector("textarea").value="An 8 second clip uploaded through RayTube Studio by the browser test."; f.requestSubmit(); return true})()`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `location.hash==="#videos" && [...document.querySelectorAll(".vrow")].some(r=>r.textContent.includes("Uploaded in the studio"))`, 30*time.Second); err != nil {
		return fmt.Errorf("after upload: %w", err)
	}
	if err := b.waitJS(ctx, `[...document.querySelectorAll(".vrow")].some(r=>r.textContent.includes("Uploaded in the studio") && r.querySelector(".pill.ready") && r.querySelector("a.mono"))`, 3*time.Minute); err != nil {
		return fmt.Errorf("upload never became ready: %w", err)
	}
	r.set("studio_upload_to_ready_s", round(time.Since(start).Seconds()))
	href, err := js[string](b, `[...document.querySelectorAll(".vrow")].find(r=>r.textContent.includes("Uploaded in the studio")).querySelector("a.mono").href`)
	if err != nil {
		return err
	}
	if err := studioCaption(ctx, b, d, root, href); err != nil {
		return fmt.Errorf("Studio captions: %w", err)
	}
	if d.Stream != "" {
		if err := b.eval(`location.hash="#live"`, nil); err != nil {
			return err
		}
		if err := b.waitJS(ctx, `!!document.querySelector("[data-stream] .pill.live")`, 20*time.Second); err != nil {
			return fmt.Errorf("control room: %w", err)
		}
		if err := b.waitJS(ctx, `(()=>{const v=document.querySelector("[data-stream] video:not([hidden])"); return !!v && v.readyState>=2})()`, 30*time.Second); err != nil {
			return fmt.Errorf("control room preview: %w", err)
		}
		if err := b.eval(`(()=>{const f=[...document.querySelectorAll("main form")].find(f=>f.textContent.includes("New stream")); f.querySelector("input[placeholder='Stream title']").value="Made in the control room"; f.requestSubmit(); return true})()`, nil); err != nil {
			return err
		}
		if err := b.waitJS(ctx, `[...document.querySelectorAll(".secret .mono")].some(m=>m.textContent.includes("?key=")) && [...document.querySelectorAll("[data-stream]")].some(c=>c.textContent.includes("Made in the control room"))`, 15*time.Second); err != nil {
			return fmt.Errorf("new stream: %w", err)
		}
		// Never save the disposable publisher credential in test artifacts.
		if err := b.eval(`document.querySelectorAll(".secret").forEach(x=>x.hidden=true)`, nil); err != nil {
			return err
		}
		_ = b.screenshot(filepath.Join(r.dir, "studio-live.png"))
	}
	if err := b.eval(`location.hash="#node"`, nil); err != nil {
		return err
	}
	if err := b.waitJS(ctx, `document.body.innerText.includes("Bytes served per minute") && document.body.innerText.includes("sandbox")`, 15*time.Second); err != nil {
		return fmt.Errorf("node page: %w", err)
	}
	_ = b.screenshot(filepath.Join(r.dir, "studio-node.png"))
	if err := b.viewport(390, 844, true); err != nil {
		return err
	}
	if err := b.eval(`location.hash="#videos"`, nil); err != nil {
		return err
	}
	time.Sleep(time.Second)
	over, _ := js[map[string]float64](b, `({scroll:document.documentElement.scrollWidth, width:innerWidth})`)
	if over["scroll"] > over["width"]+1 {
		return fmt.Errorf("studio is %v px wide on a %v px phone", over["scroll"], over["width"])
	}
	_ = b.screenshot(filepath.Join(r.dir, "studio-phone.png"))
	// The studio upload plays on the public page.
	if err := b.viewport(1280, 800, false); err != nil {
		return err
	}
	if err := b.navigate(href); err != nil {
		return err
	}
	if err := b.waitJS(ctx, watchReady, 20*time.Second); err != nil {
		return err
	}
	if err := tapPlay(b); err != nil {
		return err
	}
	if err := checkUploadedCue(ctx, b); err != nil {
		return fmt.Errorf("public caption: %w", err)
	}
	return waitPlaying(ctx, b, 1, 30*time.Second)
}

func catalogChecks(ctx context.Context, b *browser, d *standalone.Demo) error {
	// Search on the mirror finds the video through the followed, signed catalog.
	if err := b.navigate(d.Mirror.Public + "/search?q=tone"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`[...document.querySelectorAll("a.card")].some(a=>a.href.includes(%q))`, d.Video), 15*time.Second); err != nil {
		return fmt.Errorf("search: %w", err)
	}
	if err := b.navigate(d.Origin.Public + "/c/" + d.Channel); err != nil {
		return err
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`document.body.innerText.includes("signed catalog") && [...document.querySelectorAll("a.card")].some(a=>a.href.includes(%q))`, d.Video), 15*time.Second); err != nil {
		return err
	}
	if err := b.eval(`document.querySelector('main button[aria-pressed="false"]').click()`, nil); err != nil {
		return err
	}
	if err := b.navigate(d.Origin.Public + "/subscriptions"); err != nil {
		return err
	}
	if err := b.waitJS(ctx, fmt.Sprintf(`[...document.querySelectorAll("main a")].some(a=>a.pathname === %q)`, "/c/"+d.Channel), 10*time.Second); err != nil {
		return fmt.Errorf("saved subscription: %w", err)
	}
	if err := b.eval(`document.querySelector("main button").click()`, nil); err != nil {
		return err
	}
	return b.waitJS(ctx, `document.querySelector("main").textContent.includes("No followed channels")`, 10*time.Second)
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
		if err := phone.waitJS(ctx, `[...document.querySelectorAll(".chat .msg")].some(m=>m.textContent.includes("alicehello from the desktop"))`, 15*time.Second); err != nil {
			return fmt.Errorf("phone did not see it: %w", err)
		}
		if err := chatSay(phone, "bob", "hi from the phone"); err != nil {
			return err
		}
		if err := b.waitJS(ctx, `[...document.querySelectorAll(".chat .msg")].some(m=>m.textContent.includes("bobhi from the phone"))`, 60*time.Second); err != nil {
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

// chatSay fills the chat form like a person (name only if the field is showing) and sends it.
func chatSay(b *browser, name, text string) error {
	q, _ := json.Marshal(text)
	n, _ := json.Marshal(name)
	return b.eval(`(()=>{const f=document.querySelector(".chat form"), nm=f.querySelector("input.name");
		if(nm && !nm.hidden) nm.value=`+string(n)+`; f.querySelector("input:not(.name)").value=`+string(q)+`; f.requestSubmit(); return true})()`, nil)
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
	if err := b.navigate(d.WatchURL(d.Origin)); err != nil {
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
		return fmt.Errorf("%w (player: %v)", err, st)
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
