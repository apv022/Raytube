// The player: one <video> with RayTube's own controls, for videos and livestreams. It plays from
// any address that serves the video, checks every piece against the digests the channel signed, and
// moves to the next address when one fails.
import {el, icon, iconButton, swapIcon, dur, spoken, dialog, langName, mediaURL} from "./lib.js";
import {pref, setPref} from "./library.js";
import {sha256} from "./hash.js";
import {choose} from "../ui/js/choice.js";

let hlsReady = null;
export function loadHls() {
  if (window.Hls) return Promise.resolve(window.Hls);
  hlsReady ||= new Promise((done) => {
    const s = document.createElement("script");
    s.src = new URL("hls.light.min.js", import.meta.url).href;
    s.onload = () => done(window.Hls);
    s.onerror = () => { hlsReady = null; done(null); };
    document.head.append(s);
  });
  return hlsReady;
}

// checkingLoader is hls.js's own loader with a digest check in front of the result. Files are kept
// by the browser for good, so a bad copy is asked for once more past its cache: the node may have
// repaired the file since.
function checkingLoader(Hls, digestOf, onBad) {
  const Base = Hls.DefaultConfig.loader;
  return class extends Base {
    load(ctx, cfg, cb) {
      const want = digestOf(ctx.url);
      if (!want) return super.load(ctx, cfg, cb);
      super.load(ctx, cfg, {...cb, onSuccess: async (resp, stats, c, net) => {
        if ((await sha256(resp.data)) === want) return cb.onSuccess(resp, stats, c, net);
        try {
          const again = await fetch(ctx.url, {cache: "reload", credentials: "omit", signal: AbortSignal.timeout(20000)});
          const data = typeof resp.data === "string" ? await again.text() : await again.arrayBuffer();
          if (again.ok && (await sha256(data)) === want) return cb.onSuccess({...resp, data}, stats, c, net);
        } catch { /* gone as well */ }
        onBad(ctx.url);
        cb.onError({code: 0, text: "changed on the way"}, c, net, stats);
      }});
    }
  };
}

const RATES = [0.25, 0.5, 0.75, 1, 1.25, 1.5, 1.75, 2, 3];
const touch = matchMedia("(pointer: coarse)");

export class Player {
  // o: {live, title, poster, chapters, duration, onended, onnext, onprogress, ontheater, embed, RT}
  constructor(o) {
    this.o = o;
    this.RT = o.RT || {};
    this.ac = new AbortController();
    this.sources = [];
    this.at = -1;
    this.dead = false;
    this.tracks = [];
    this.build();
  }

  on(t, ev, f, opt) { t.addEventListener(ev, f, {signal: this.ac.signal, ...opt}); }

  build() {
    const o = this.o, v = this.video = el("video", {playsinline: true, preload: "metadata", crossorigin: "anonymous", tabindex: "-1", "aria-label": o.title});
    if (o.poster) v.poster = o.poster;
    v.volume = pref("volume");
    v.muted = pref("muted");
    v.loop = !o.live && !o.embed && pref("loop");
    v.disableRemotePlayback = false;
    this.caps = el("div", {class: "p-caps", "data-size": pref("captionSize"), "aria-hidden": "true"});
    this.msg = el("div", {class: "p-msg", role: "status"});
    this.flash = el("div", {class: "p-flash", "aria-hidden": "true"});
    this.big = el("button", {class: "p-big", type: "button", "aria-label": "Play", onclick: () => this.toggle()}, icon("play"));
    this.playB = iconButton("Play", "play", () => this.toggle(), {class: "p-btn", "data-icon": "play"});
    this.nextB = iconButton("Next video", "skip-next", () => o.onnext?.(), {class: "p-btn", hidden: !o.onnext});
    this.muteB = iconButton("Mute", "volume", () => this.mute(), {class: "p-btn p-vol-b", "data-icon": "volume"});
    this.vol = el("input", {class: "p-vol", type: "range", min: 0, max: 1, step: 0.05, value: v.muted ? 0 : v.volume, "aria-label": "Volume"});
    this.time = el("span", {class: "p-time"});
    this.chapB = el("button", {class: "p-chapter", type: "button", hidden: true, onclick: () => o.onchapters?.()});
    this.liveB = el("button", {class: "p-live", type: "button", hidden: !o.live, onclick: () => this.toLive()}, el("i"), "Live");
    this.capB = iconButton("Captions", "captions", () => this.toggleCaptions(), {class: "p-btn", hidden: true, "aria-pressed": "false"});
    this.setB = iconButton("Playback settings", "settings", () => this.settings(), {class: "p-btn"});
    this.pipB = iconButton("Picture in picture", "pip", () => this.pip(), {class: "p-btn p-wide", hidden: !document.pictureInPictureEnabled || o.embed});
    this.theB = iconButton("Theater view", "theater", () => o.ontheater?.(), {class: "p-btn p-wide", hidden: !o.ontheater});
    this.fullB = iconButton("Full screen", "expand", () => this.full(), {class: "p-btn", "data-icon": "expand"});
    this.seek = el("input", {class: "p-seek", type: "range", min: 0, max: 1000, step: 1, value: 0, "aria-label": "Seek"});
    this.marks = el("div", {class: "p-marks", "aria-hidden": "true"});
    this.tip = el("div", {class: "p-tip", hidden: true, "aria-hidden": "true"}, this.tipPic = el("div", {class: "p-pic", hidden: true}), this.tipText = el("span"));
    this.bar = el("div", {class: "p-seekbar"}, el("div", {class: "p-rail"}, el("i", {class: "p-buf"}), el("i", {class: "p-done"})), this.marks, this.seek, this.tip);
    this.ui = el("div", {class: "p-ui"}, o.live ? null : this.bar,
      el("div", {class: "p-row"}, this.playB, this.nextB, this.muteB, this.vol, this.time, this.liveB, this.chapB, el("span", {class: "ui-spacer"}), this.capB, this.setB, this.pipB, this.theB, this.fullB));
    this.root = el("div", {class: "player", role: "region", "aria-label": "Video player", "data-live": !!o.live, "data-paused": true, tabindex: "0"}, v, this.caps, this.flash, this.msg, this.big, this.ui);
    this.events();
  }

  events() {
    const v = this.video, o = this.o, r = this.root;
    this.on(v, "play", () => { delete r.dataset.paused; r.dataset.started = ""; this.playState(); this.wake(); });
    this.on(v, "pause", () => { r.dataset.paused = ""; this.playState(); this.wake(); this.report(true); });
    this.on(v, "ended", () => { r.dataset.paused = ""; this.report(true); o.onended?.(); });
    this.on(v, "waiting", () => { r.dataset.waiting = ""; });
    for (const e of ["playing", "canplay", "seeked"]) this.on(v, e, () => { delete r.dataset.waiting; if (e === "playing") { this.say(""); if (!o.live && this.run) this.RT.state = "playing"; } });
    this.on(v, "timeupdate", () => this.tick());
    this.on(v, "progress", () => this.buffered());
    this.on(v, "loadedmetadata", () => { v.playbackRate = v.defaultPlaybackRate = o.live ? 1 : pref("rate"); this.tick(); this.drawMarks(); r.style.setProperty("--ratio", v.videoWidth && v.videoHeight ? String(v.videoWidth / v.videoHeight) : ""); });
    this.on(v, "volumechange", () => {
      swapIcon(this.muteB, v.muted || !v.volume ? "mute" : "volume");
      this.muteB.setAttribute("aria-label", v.muted || !v.volume ? "Unmute" : "Mute");
      this.vol.value = v.muted ? 0 : v.volume;
      this.vol.style.setProperty("--fill", (v.muted ? 0 : v.volume) * 100 + "%");
      setPref("volume", v.volume); setPref("muted", v.muted);
    });
    this.vol.style.setProperty("--fill", (v.muted ? 0 : v.volume) * 100 + "%");
    if (v.muted) swapIcon(this.muteB, "mute");
    this.on(this.vol, "input", () => { v.muted = false; v.volume = Number(this.vol.value); });
    this.on(this.seek, "input", () => { this.seekTo((this.seek.value / 1000) * this.duration); });
    this.on(this.bar, "pointermove", (e) => this.hover(e));
    this.on(this.bar, "pointerleave", () => { this.tip.hidden = true; });
    this.on(r, "pointermove", (e) => { if (e.pointerType !== "touch") this.wake(); });
    this.on(r, "pointerleave", (e) => { if (e.pointerType !== "touch" && !v.paused) r.dataset.idle = ""; });
    this.on(r, "focusin", () => this.wake());
    // A tap shows or hides the controls; a click plays or pauses. A double tap at a side skips.
    let lastTap = 0, single = 0;
    this.on(v, "click", (e) => {
      const now = Date.now();
      if (e.pointerType === "touch" || (touch.matches && e.pointerType !== "mouse")) {
        const box = v.getBoundingClientRect(), x = (e.clientX - box.left) / box.width;
        if (now - lastTap < 300 && !o.live && (x < 0.35 || x > 0.65)) { clearTimeout(single); this.skip(x < 0.5 ? -10 : 10); this.wake(); }
        else single = setTimeout(() => { if ("idle" in r.dataset || !("started" in r.dataset)) { if (!("started" in r.dataset)) this.toggle(); this.wake(); } else if (!v.paused) r.dataset.idle = ""; }, 220);
        lastTap = now;
      } else single = setTimeout(() => this.toggle(), 180);
    });
    this.on(v, "dblclick", (e) => { if (e.pointerType !== "touch" && !touch.matches) { clearTimeout(single); this.full(); } });
    this.on(document, "fullscreenchange", () => { const f = document.fullscreenElement === r; swapIcon(this.fullB, f ? "shrink" : "expand"); this.fullB.setAttribute("aria-label", f ? "Leave full screen" : "Full screen"); });
    // iPhones play full screen in their own player, which only shows native captions.
    this.on(v, "webkitbeginfullscreen", () => { if (this.track) this.track.track.mode = "showing"; });
    this.on(v, "webkitendfullscreen", () => { if (this.track) this.track.track.mode = "hidden"; });
    this.on(document, "keydown", (e) => this.key(e));
    this.saver = setInterval(() => { if (!v.paused) this.report(); }, 5000);
    this.on(window, "pagehide", () => this.report(true));
    if ("mediaSession" in navigator && !o.embed) {
      try { navigator.mediaSession.metadata = new MediaMetadata({title: o.title, artist: o.artist || "", artwork: o.poster ? [{src: new URL(o.poster, location.href).href}] : []}); } catch { /* optional */ }
      const h = (n, f) => { try { navigator.mediaSession.setActionHandler(n, f); } catch { /* not supported */ } };
      h("play", () => this.play()); h("pause", () => v.pause());
      if (!o.live) { h("seekbackward", () => this.skip(-10)); h("seekforward", () => this.skip(10)); h("seekto", (d) => this.seekTo(d.seekTime)); }
      if (o.onnext) h("nexttrack", o.onnext);
    }
  }

  get duration() { const d = this.video.duration; return Number.isFinite(d) && d > 0 ? d : this.o.duration || 0; }
  playState() {
    const p = this.video.paused;
    swapIcon(this.playB, p ? "play" : "pause");
    this.playB.setAttribute("aria-label", p ? "Play" : "Pause");
    this.playB.title = p ? "Play (k)" : "Pause (k)";
  }
  wake() {
    delete this.root.dataset.idle;
    clearTimeout(this.idle);
    this.idle = setTimeout(() => { if (!this.video.paused && !this.ui.matches(":focus-within:has(:focus-visible)") && !document.querySelector(".ui-choice")) this.root.dataset.idle = ""; }, 2800);
  }
  say(text, action) { this.msg.replaceChildren(...(text ? [el("span", {text}), action].filter(Boolean) : [])); this.root.toggleAttribute("data-msg", !!text); }
  pop(ico, text) {
    this.flash.replaceChildren(ico ? icon(ico) : "", text ? el("span", {text}) : "");
    this.flash.classList.remove("on");
    void this.flash.offsetWidth;
    this.flash.classList.add("on");
  }
  play() { return this.lazy ? this.begin() : this.video.play().catch(() => { this.root.dataset.paused = ""; }); }
  toggle() { if (this.lazy) return this.begin(); if (this.stuck) return this.retry(); this.video.paused ? this.play() : this.video.pause(); }
  mute() { const v = this.video; if (v.muted || !v.volume) { v.muted = false; if (!v.volume) v.volume = 0.5; } else v.muted = true; }
  seekTo(t) { const v = this.video; t = Math.max(0, Math.min(t, this.duration || t)); if (this.lazy) { this.start = t; return this.begin(); } v.currentTime = t; this.tick(t); this.wake(); }
  skip(d) { if (this.o.live) return; this.seekTo((this.lazy ? this.start : this.video.currentTime) + d); this.pop(d < 0 ? "back10" : "forward10", Math.abs(d) + " s"); }
  toLive() { const h = this.hls; if (h?.liveSyncPosition) this.video.currentTime = h.liveSyncPosition; this.play(); }
  rate(x) { this.video.playbackRate = this.video.defaultPlaybackRate = x; setPref("rate", x); this.pop("gauge", x + "×"); }
  async pip() { try { document.pictureInPictureElement ? await document.exitPictureInPicture() : await this.video.requestPictureInPicture(); } catch { /* refused */ } }
  async full() {
    try {
      if (document.fullscreenElement) return void await document.exitFullscreen();
      if (this.root.requestFullscreen) { await this.root.requestFullscreen(); await screen.orientation?.lock?.(this.video.videoWidth >= this.video.videoHeight ? "landscape" : "portrait").catch(() => {}); return; }
    } catch { /* fall through */ }
    this.video.webkitEnterFullscreen?.();
  }
  report(force) { const t = this.video.currentTime; if (this.o.onprogress && t > 0 && (force || !this.video.paused)) this.o.onprogress(t, this.duration); }

  tick(t = this.video.currentTime) {
    const d = this.duration;
    if (this.o.live) { this.time.textContent = ""; const h = this.hls; if (h) this.liveB.toggleAttribute("data-behind", h.latency > 12); return; }
    const f = d ? t / d : 0;
    if (document.activeElement !== this.seek || !this.seek.matches(":active")) this.seek.value = Math.round(f * 1000);
    this.bar.style.setProperty("--at", f * 100 + "%");
    this.seek.setAttribute("aria-valuetext", `${spoken(t)} of ${spoken(d)}`);
    const s = `${dur(t)} / ${dur(d)}`;
    if (this.time.textContent !== s) this.time.textContent = s;
    const c = this.chapterAt(t);
    this.chapB.hidden = !c;
    if (c && this.chapB.textContent !== c.title) this.chapB.textContent = c.title;
    this.buffered();
  }
  buffered() {
    const b = this.video.buffered, t = this.video.currentTime, d = this.duration;
    let end = 0;
    for (let i = 0; i < b.length; i++) if (b.start(i) <= t + 0.5 && b.end(i) > end) end = b.end(i);
    if (d) this.bar.style.setProperty("--buf", (end / d) * 100 + "%");
  }
  chapterAt(t) { let c = null; for (const x of this.o.chapters || []) if (x.at <= t + 0.01) c = x; return c; }
  drawMarks() {
    const d = this.duration;
    this.marks.replaceChildren(...(d ? (this.o.chapters || []).filter((c) => c.at > 0 && c.at < d) : []).map((c) => { const i = el("i"); i.style.setProperty("--x", (c.at / d) * 100 + "%"); return i; }));
  }
  hover(e) {
    if (e.pointerType === "touch" || !this.duration) return;
    const b = this.bar.getBoundingClientRect(), f = Math.max(0, Math.min(1, (e.clientX - b.left) / b.width)), t = f * this.duration, sb = this.board;
    this.tip.hidden = false;
    this.tip.style.setProperty("--x", f * 100 + "%");
    const c = this.chapterAt(t);
    this.tipText.textContent = (c ? c.title + " · " : "") + dur(t);
    this.tipPic.hidden = !sb;
    if (sb) {
      const i = Math.min(sb.count - 1, Math.floor(t / sb.interval)), s = this.tipPic.style;
      s.setProperty("inline-size", sb.width + "px"); s.setProperty("block-size", sb.height + "px");
      s.setProperty("background-image", `url("${sb.url}")`);
      s.setProperty("background-position", `-${(i % sb.cols) * sb.width}px -${Math.floor(i / sb.cols) * sb.height}px`);
    }
    const half = this.tip.offsetWidth / 2, x = Math.max(half, Math.min(b.width - half, f * b.width));
    this.tip.style.setProperty("--x", x + "px");
  }

  // --- where it plays from ---
  // setVideo takes the manifest and the addresses that serve it, best first ("" = this node).
  setVideo({ch, vid, manifest, bases, start = 0}) {
    this.vod = {ch, vid, m: manifest, digests: new Map((manifest?.files || []).map((f) => [f.path, f.sha256]))};
    this.sources = bases;
    this.start = start;
    this.play1 = this.o.autostart;
    const first = bases[0];
    this.setCaptions((manifest.captions || []).map((k) => ({lang: k.lang, label: k.label, src: this.url(first, k.path)})));
    this.board = manifest.storyboard ? {...manifest.storyboard, url: this.url(first, manifest.storyboard.path)} : null;
    this.drawMarks();
    this.o.onsource?.(first);
    if (this.play1) return this.next(0);
    // Nothing of the video is fetched before somebody presses play: it is the creator's uplink.
    this.lazy = true;
    this.RT.source = first || location.origin;
    this.RT.state = "ready";
    this.tick(start);
  }
  begin() {
    this.lazy = false;
    this.play1 = true;
    this.root.dataset.started = this.root.dataset.waiting = "";
    this.video.play().catch(() => {}); // inside the tap, so phones allow the real one below
    this.next(0);
  }
  // url is a file's address at a source; the Studio's preview has its own.
  url(base, f) { return this.o.url ? this.o.url(f) : mediaURL(base, this.vod.ch, this.vod.vid, f); }
  digestOf = (url) => {
    const mark = this.o.url ? this.o.url("") : `/c/${this.vod.ch}/v/${this.vod.vid}/`, i = url.indexOf(mark);
    return i < 0 ? null : this.vod.digests.get(decodeURIComponent(url.slice(i + mark.length).split("?")[0])) || null;
  };
  // next moves to source i, keeping the place.
  async next(i) {
    if (this.dead) return;
    const v = this.video;
    this.stuck = false;
    clearTimeout(this.retryTimer);
    if (i >= this.sources.length) return this.giveUp();
    const base = this.sources[i], again = this.at >= 0;
    const resume = again ? v.currentTime || this.start : this.start, playing = again ? !v.paused || this.wanted : this.play1;
    this.wanted = playing;
    this.at = i;
    this.RT.source = base || location.origin;
    this.RT.state = "loading";
    if (again) { this.RT.failovers = (this.RT.failovers || 0) + 1; this.say("Switching to another copy…"); }
    this.o.onsource?.(base);
    const run = (this.run = {});
    this.hls?.destroy();
    this.hls = null;
    const {m} = this.vod, url = (f) => this.url(base, f);
    if (i || again) { // the first source's were set up already
      this.board = m.storyboard ? {...m.storyboard, url: url(m.storyboard.path)} : null;
      this.setCaptions((m.captions || []).map((c) => ({lang: c.lang, label: c.label, src: url(c.path)})));
    }
    const failed = (why) => { if (run !== this.run || this.dead) return; this.RT.error = why; this.run = null; this.next(i + 1); };
    // A source that connects and then sends nothing fails too.
    const armed = Date.now();
    let last = v.currentTime, moved = armed;
    clearInterval(this.watchdog);
    this.watchdog = setInterval(() => {
      if (run !== this.run) return;
      if (v.currentTime !== last || (v.paused && v.readyState >= 1)) { last = v.currentTime; moved = Date.now(); }
      else if (Date.now() - moved > 20000 && navigator.onLine) failed("no data for 20 seconds");
    }, 1000);
    const Hls = await loadHls();
    if (run !== this.run || this.dead) return;
    if (Hls?.isSupported()) {
      const loader = checkingLoader(Hls, this.digestOf, (u) => { this.bad = base || location.origin; failed("a changed file was refused: " + u); });
      const h = (this.hls = new Hls({maxBufferLength: 30, maxMaxBufferLength: 60, maxBufferSize: 12e6, startPosition: resume > 0 ? resume : -1, loader,
        capLevelToPlayerSize: true, fragLoadingMaxRetry: 2, manifestLoadingMaxRetry: 1, levelLoadingMaxRetry: 2}));
      this.RT.hls = h;
      let media = 0;
      h.on(Hls.Events.ERROR, (_, d) => {
        if (!d.fatal) return;
        if (d.type === "mediaError" && media++ < 2) return h.recoverMediaError();
        failed(d.type + ": " + d.details);
      });
      h.on(Hls.Events.MANIFEST_PARSED, () => { this.pickQuality(); this.RT.state = "ready"; if (playing) this.play(); });
      h.on(Hls.Events.LEVEL_SWITCHED, () => { this.RT.height = h.levels[h.currentLevel]?.height; });
      h.loadSource(url(m.master));
      h.attachMedia(v);
      return;
    }
    // Safari on phones plays HLS by itself; anything else gets the MP4.
    v.src = v.canPlayType("application/vnd.apple.mpegurl") ? url(m.master) : url(m.mp4);
    v.onerror = () => failed("media error " + (v.error?.code || ""));
    v.onloadedmetadata = () => { this.RT.state = "ready"; if (resume > 0) v.currentTime = resume; if (playing) this.play(); };
  }
  giveUp() {
    this.stuck = true;
    this.RT.state = "stuck";
    this.start = this.video.currentTime || this.start;
    clearInterval(this.watchdog);
    let left = (this.pause = Math.min((this.pause || 5) * 2, 60));
    const say = () => this.say(`Nobody is serving this video right now. Trying again in ${left} s.`, el("button", {class: "ui-button", type: "button", "data-size": "sm", onclick: () => this.retry(), text: "Try now"}));
    say();
    const step = () => { if (this.dead) return; if (--left <= 0) return this.retry(); say(); this.retryTimer = setTimeout(step, 1000); };
    this.retryTimer = setTimeout(step, 1000);
  }
  retry() { this.say("Trying again…"); this.next(0); }

  // setLive plays a livestream's playlist, and keeps trying while the page says it is live.
  async setLive(src) {
    const v = this.video, run = (this.run = {});
    this.hls?.destroy();
    this.hls = null;
    const Hls = await loadHls();
    if (run !== this.run || this.dead) return;
    const again = () => { if (run === this.run && !this.dead) setTimeout(() => { if (run === this.run && !this.dead) this.setLive(src); }, 2000); };
    if (Hls?.isSupported()) {
      const h = (this.hls = new Hls({liveSyncDurationCount: 3, manifestLoadingMaxRetry: 6, levelLoadingMaxRetry: 6}));
      this.RT.hls = h;
      h.on(Hls.Events.ERROR, (_, d) => { if (!d.fatal) return; if (d.type === "mediaError") h.recoverMediaError(); else again(); });
      h.on(Hls.Events.MANIFEST_PARSED, () => { this.pickQuality(); if (this.o.autostart || this.wanted || "started" in this.root.dataset) this.play(); });
      h.loadSource(src);
      h.attachMedia(v);
    } else { v.src = src; v.onerror = again; }
  }
  stopLive() { this.run = null; this.hls?.destroy(); this.hls = null; this.video.removeAttribute("src"); this.video.load(); }

  pickQuality() {
    const h = this.hls, want = pref("quality");
    if (!h || !want) return;
    let best = -1;
    h.levels.forEach((l, i) => { if (Math.min(l.height, l.width || l.height) <= want && (best < 0 || l.height > h.levels[best].height)) best = i; });
    if (want < 0) best = 0; // "save data": the smallest
    if (best >= 0) h.nextLevel = best;
  }

  // --- captions ---
  setCaptions(list) {
    for (const t of this.tracks) t.remove();
    this.tracks = list.map((c) => {
      const t = el("track", {kind: "subtitles", srclang: c.lang, label: c.label || langName(c.lang), src: c.src});
      this.on(t, "load", () => { this.o.ontrack?.(t); });
      this.on(t, "error", () => { this.o.ontrack?.(t); });
      t.track.addEventListener?.("cuechange", () => { if (this.track === t) this.showCue(); });
      this.video.append(t);
      t.track.mode = "disabled";
      return t;
    });
    this.capB.hidden = !list.length;
    this.track = null;
    const want = pref("captions");
    if (want) this.useTrack(this.tracks.find((t) => t.srclang === want) || this.tracks.find((t) => t.srclang.split("-")[0] === want.split("-")[0]) || null, false);
    else this.showCue();
    this.o.ontracks?.(this.tracks);
  }
  useTrack(t, save = true) {
    if (this.track) this.track.track.mode = "disabled";
    this.track = t;
    if (t) t.track.mode = "hidden"; // drawn below, above the controls and in the chosen size
    this.capB.setAttribute("aria-pressed", String(!!t));
    if (save) setPref("captions", t ? t.srclang : "");
    this.showCue();
  }
  toggleCaptions() {
    if (this.track) return this.useTrack(null);
    const lang = navigator.language.split("-")[0];
    this.useTrack(this.tracks.find((t) => t.srclang.split("-")[0] === lang) || this.tracks[0] || null);
  }
  showCue() {
    const cues = this.track ? [...(this.track.track.activeCues || [])] : [];
    this.caps.replaceChildren(...cues.flatMap((c) => (c.getCueAsHTML?.().textContent ?? c.text).split("\n")).map((l) => el("span", {text: l})));
  }

  // --- settings menus ---
  async settings() {
    const h = this.hls, q = pref("quality"), live = this.o.live;
    const now = h && h.currentLevel >= 0 ? h.levels[h.currentLevel] : null;
    const pick = await choose(this.setB, {title: "Playback", options: [
      h && h.levels.length > 1 && {value: "q", label: "Quality", hint: (q > 0 ? `Up to ${q}p` : q < 0 ? "Save data" : "Automatic") + (now ? `, now ${now.height}p` : "")},
      !live && {value: "s", label: "Speed", hint: this.video.playbackRate === 1 ? "Normal" : this.video.playbackRate + "×"},
      this.tracks.length && {value: "c", label: "Captions", hint: this.track ? this.track.label : "Off"},
      this.tracks.length && {value: "z", label: "Caption size", hint: {s: "Small", m: "Medium", l: "Large"}[pref("captionSize")]},
      !live && !this.o.embed && {value: "l", label: this.video.loop ? "Stop repeating" : "Repeat this video"},
      touch.matches ? null : {value: "k", label: "Keyboard shortcuts"},
    ].filter(Boolean)});
    if (pick === "q") {
      const v = await choose(this.setB, {title: "Quality", value: q, options: [{value: 0, label: "Automatic", hint: "Follows your connection"},
        ...[...new Set(h.levels.map((l) => Math.min(l.height, l.width || l.height)))].sort((a, b) => b - a).map((n) => ({value: n, label: n + "p"})), {value: -1, label: "Save data", hint: "Always the smallest"}]});
      if (v !== null) { setPref("quality", v); if (v === 0) h.nextLevel = -1; else this.pickQuality(); }
    } else if (pick === "s") {
      const v = await choose(this.setB, {title: "Speed", value: this.video.playbackRate, options: RATES.map((r) => ({value: r, label: r === 1 ? "Normal" : r + "×"}))});
      if (v !== null) this.rate(v);
    } else if (pick === "c") {
      const v = await choose(this.setB, {title: "Captions", value: this.track?.srclang || "", options: [{value: "", label: "Off"}, ...this.tracks.map((t) => ({value: t.srclang, label: t.label}))]});
      if (v !== null) this.useTrack(this.tracks.find((t) => t.srclang === v) || null);
    } else if (pick === "z") {
      const v = await choose(this.setB, {title: "Caption size", value: pref("captionSize"), options: [{value: "s", label: "Small"}, {value: "m", label: "Medium"}, {value: "l", label: "Large"}]});
      if (v !== null) { setPref("captionSize", v); this.caps.dataset.size = v; }
    } else if (pick === "l") { this.video.loop = !this.video.loop; setPref("loop", this.video.loop); }
    else if (pick === "k") this.help();
  }
  help() {
    const rows = [["k or space", "Play or pause"], ["j, l", "Back or forward 10 seconds"], ["← →", "Back or forward 5 seconds"], ["0 to 9", "Jump to 0% to 90%"], ["Ctrl + ← →", "Previous or next chapter"],
      [", .", "One frame back or forward (paused)"], ["< >", "Slower or faster"], ["↑ ↓", "Volume (with the player focused)"], ["m", "Mute"], ["c", "Captions"], ["f", "Full screen"], ["t", "Theater view"], ["i", "Picture in picture"], ["Shift + N", "Next video"], ["/", "Search"], ["?", "This list"]];
    dialog("Keyboard shortcuts", el("dl", {class: "keys"}, rows.map(([k, t]) => [el("dt", {}, el("kbd", {class: "ui-kbd", text: k})), el("dd", {text: t})])));
  }

  key(e) {
    if (e.defaultPrevented || e.altKey || e.metaKey || document.querySelector("dialog[open], .ui-choice")) return;
    const t = e.target, inside = this.root.contains(t);
    if (t.closest?.("input:not([type=range]), textarea, select, [contenteditable]")) return;
    const v = this.video, live = this.o.live, k = e.key;
    const done = () => { e.preventDefault(); this.wake(); };
    if (e.ctrlKey) {
      if (!live && (k === "ArrowRight" || k === "ArrowLeft") && this.o.chapters?.length) {
        const cs = this.o.chapters, now = v.currentTime, to = k === "ArrowRight" ? cs.find((c) => c.at > now + 0.5) : [...cs].reverse().find((c) => c.at < now - 3) || cs[0];
        if (to) { this.seekTo(to.at); this.pop("chapters", to.title); }
        done();
      }
      return;
    }
    const range = t.matches?.("input[type=range]");
    if (k === "k" || (k === " " && !t.closest?.("button, a, summary, input"))) { this.toggle(); this.pop(v.paused ? "pause" : "play"); return done(); }
    if (!live) {
      if (k === "j" || k === "l") { this.skip(k === "j" ? -10 : 10); return done(); }
      if (k === "ArrowLeft" || k === "ArrowRight") { if (range && t !== this.seek) return; if (t.closest?.("[role=group], [role=tablist], .ui-chips")) return; this.seekTo(v.currentTime + (k === "ArrowLeft" ? -5 : 5)); this.pop(k === "ArrowLeft" ? "back10" : "forward10", "5 s"); return done(); }
      if (/^[0-9]$/.test(k)) { this.seekTo((this.duration * Number(k)) / 10); return done(); }
      if (k === "Home" && inside) { this.seekTo(0); return done(); }
      if ((k === "," || k === ".") && v.paused) { this.seekTo(v.currentTime + (k === "," ? -1 : 1) / 30); return done(); }
      if (k === "<" || k === ">") { const i = RATES.indexOf(v.playbackRate); this.rate(RATES[Math.max(0, Math.min(RATES.length - 1, (i < 0 ? 3 : i) + (k === "<" ? -1 : 1)))]); return done(); }
      if (k === "N" && this.o.onnext) { this.o.onnext(); return done(); }
    }
    if (inside && !range && (k === "ArrowUp" || k === "ArrowDown")) { v.muted = false; v.volume = Math.max(0, Math.min(1, v.volume + (k === "ArrowUp" ? 0.05 : -0.05))); this.pop("volume", Math.round(v.volume * 100) + "%"); return done(); }
    if (k === "m") { this.mute(); return done(); }
    if (k === "c" && this.tracks.length) { this.toggleCaptions(); return done(); }
    if (k === "f") { this.full(); return done(); }
    if (k === "t" && this.o.ontheater) { this.o.ontheater(); return done(); }
    if (k === "i" && !this.pipB.hidden) { this.pip(); return done(); }
    if (k === "?") { this.help(); return done(); }
  }

  destroy() {
    this.report(true);
    this.dead = true;
    this.run = null;
    clearInterval(this.saver); clearInterval(this.watchdog); clearTimeout(this.retryTimer); clearTimeout(this.idle);
    this.ac.abort();
    this.hls?.destroy();
    this.video.removeAttribute("src");
    this.video.load();
  }
}
