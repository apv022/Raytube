// RayTube's public viewer: home, channel, search, watch and live pages. No account, no cookies,
// no third-party requests. Everything that came from a catalog or a chat is put in the page as
// text (never as HTML). Media can come from this node or, when it fails, from the channel's
// other endpoints listed in its signed catalog.
"use strict";
(() => {
const main = document.getElementById("main");
// window.RT exposes the player's state (read-only) for people debugging playback and for tests.
const RT = (window.RT = { page: "", source: "", state: "", error: "", failovers: 0, latency: null });

function el(tag, attrs, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k === "class") e.className = v;
    else if (k === "text") e.textContent = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else e.setAttribute(k, v === true ? "" : String(v));
  }
  for (const k of kids.flat()) if (k != null) e.append(k instanceof Node ? k : document.createTextNode(String(k)));
  return e;
}
const api = async (p) => {
  const r = await fetch(p, { credentials: "omit" });
  if (!r.ok) throw new Error(r.status === 404 ? "Not found" : "Error " + r.status);
  return r.json();
};
const dur = (s) => {
  s = Math.round(s || 0);
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), x = String(s % 60).padStart(2, "0");
  return h ? `${h}:${String(m).padStart(2, "0")}:${x}` : `${m}:${x}`;
};
const when = (t) => {
  const d = new Date(t);
  return isNaN(d) ? "" : d.toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
};
// Only http(s) endpoints from a verified catalog are ever used as media bases.
const okBase = (u) => typeof u === "string" && /^https?:\/\/[^\s/]+$/.test(u.replace(/\/+$/, ""));
const mediaURL = (base, ch, vid, file) => `${base || ""}/c/${encodeURIComponent(ch)}/v/${encodeURIComponent(vid)}/${file.split("/").map(encodeURIComponent).join("/")}`;
const watchHref = (l) => (l.here || !l.endpoint ? "" : l.endpoint) + `/w/${l.channel}/${l.id}`;

function card(l) {
  const base = l.here ? "" : l.endpoint || "";
  const img = l.thumb ? el("img", { src: mediaURL(base, l.channel, l.id, l.thumb), alt: "", loading: "lazy" }) : null;
  return el("a", { class: "card", href: watchHref(l) },
    el("div", { class: "thumb" }, img, el("span", { class: "badge", text: dur(l.duration) })),
    el("div", { class: "t", text: l.title }),
    el("div", { class: "s", text: `@${l.handle} · ${when(l.published)}` }));
}
function liveCard(x) {
  return el("a", { class: "card", href: `/l/${x.channel}/${x.id}` },
    el("div", { class: "thumb" }, el("span", { class: "badge live", text: x.state === "live" ? "LIVE" : x.state })),
    el("div", { class: "t", text: x.title }), el("div", { class: "s", text: "@" + x.handle }));
}
function render(...kids) { main.replaceChildren(...kids); }
function fail(e) { render(el("h1", { text: "Something went wrong" }), el("p", { class: "muted", text: e.message || String(e) })); }

async function home() {
  const d = await api("/api/home");
  document.getElementById("node").textContent = d.node ? "Node " + d.node : "";
  const parts = [];
  if (d.live.length) parts.push(el("h2", { text: "Live and upcoming" }), el("div", { class: "grid" }, d.live.map(liveCard)));
  parts.push(el("h2", { text: "Latest videos" }));
  parts.push(d.videos.length ? el("div", { class: "grid" }, d.videos.map(card)) : el("p", { class: "muted", text: "No videos yet." }));
  if (d.channels.length) parts.push(el("h2", { text: "Channels" }), el("div", { class: "chips" }, d.channels.map((c) =>
    el("a", { class: "chip", href: "/c/" + c.id, text: `${c.name} @${c.handle}` }))));
  render(...parts);
}

async function search() {
  const q = new URLSearchParams(location.search).get("q") || "";
  document.querySelector(".search input").value = q;
  document.title = q + " · RayTube";
  const d = await api("/api/search?q=" + encodeURIComponent(q));
  render(el("h1", { text: q ? `Results for “${q}”` : "All videos" }),
    d.channels.length ? el("div", { class: "chips" }, d.channels.map((c) => el("a", { class: "chip", href: "/c/" + c.id, text: `${c.name} @${c.handle}` }))) : null,
    d.videos.length ? el("div", { class: "grid" }, d.videos.map(card)) : el("p", { class: "muted", text: "Nothing matched." }));
}

async function channel(ch) {
  const d = await api("/api/channel/" + encodeURIComponent(ch));
  document.title = d.profile.name + " · RayTube";
  render(el("div", { class: "profile" }, el("div", {}, el("h1", { text: d.profile.name }),
      el("div", { class: "muted", text: `@${d.profile.handle} · ${d.videos.length} videos` }))),
    d.profile.description ? el("div", { class: "desc", text: d.profile.description }) : null,
    d.live.length ? el("div", {}, el("h2", { text: "Live" }), el("div", { class: "grid" },
      d.live.map((x) => liveCard({ ...x, channel: d.channel, handle: d.profile.handle })))) : null,
    el("h2", { text: "Videos" }),
    d.videos.length ? el("div", { class: "grid" }, d.videos.map(card)) : el("p", { class: "muted", text: "No videos yet." }),
    el("p", { class: "source", text: "Channel ID " + d.channel + " (signed catalog #" + d.seq + ")" }));
}

// --- VOD player with failover -------------------------------------------------------------
function attach(video, src, live, onFatal) {
  if (window.Hls && Hls.isSupported()) {
    const hls = new Hls(live ? { liveSyncDurationCount: 3, manifestLoadingMaxRetry: 6, levelLoadingMaxRetry: 6 } : { maxBufferLength: 30, maxMaxBufferLength: 60, maxBufferSize: 12e6 }); // a viewer who leaves early wastes less of the node's upload
    hls.on(Hls.Events.ERROR, (_, d) => { if (d.fatal) onFatal(d.type + ": " + d.details, hls); });
    hls.loadSource(src);
    hls.attachMedia(video);
    return hls;
  }
  if (video.canPlayType("application/vnd.apple.mpegurl")) { // Safari and iOS play HLS natively
    video.src = src;
    video.onerror = () => onFatal("media error", null);
    return null;
  }
  return undefined;
}

async function watch(ch, vid) {
  RT.page = "watch";
  const d = await api(`/api/video/${encodeURIComponent(ch)}/${encodeURIComponent(vid)}`);
  document.title = d.title + " · RayTube";
  const bases = [];
  if (d.here) bases.push("");
  for (const e of d.endpoints || []) {
    const b = e.replace(/\/+$/, "");
    if (okBase(b) && b !== location.origin && !bases.includes(b)) bases.push(b);
  }
  const video = el("video", { controls: true, playsinline: true, preload: "metadata", crossorigin: "anonymous" });
  const overlay = el("div", { class: "overlay" });
  const source = el("div", { class: "source" });
  render(el("div", { class: "watch solo" }, el("div", {},
    el("div", { class: "player" }, video, overlay),
    el("div", { class: "meta" }, el("h1", { text: d.title }),
      el("a", { class: "ch", href: "/c/" + d.channel, text: `${d.profile ? d.profile.name + " @" + d.profile.handle : d.channel}` }),
      el("span", { class: "muted", text: " · " + when(d.published) + (d.unlisted ? " · Unlisted" : "") })),
    d.description ? el("div", { class: "desc", text: d.description }) : null, source)));
  if (!bases.length) { overlay.textContent = "No node can serve this video right now."; RT.state = "unavailable"; return; }

  let i = -1, hls = null, resumeAt = 0, stallTimer = 0, manifest = d.here ? d.manifest : null;
  let resume = false;
  const next = async (why) => {
    clearTimeout(stallTimer);
    // Remember where the viewer was before detaching (detaching resets the clock).
    resumeAt = video.currentTime || resumeAt;
    resume = resume || (i >= 0 && (!video.paused || RT.state === "buffering"));
    if (hls) { hls.destroy(); hls = null; }
    if (++i >= bases.length) { overlay.textContent = "This video can't be played right now."; RT.state = "unavailable"; RT.error = why || ""; return; }
    if (i > 0) { RT.failovers++; overlay.textContent = "Switching source…"; }
    const base = bases[i];
    try {
      if (!manifest || base !== "") {
        const r = await fetch(mediaURL(base, ch, vid, "manifest.json"), { credentials: "omit" });
        if (!r.ok) throw new Error("manifest " + r.status);
        const m = await r.json();
        if (m.channel !== ch || m.video !== vid) throw new Error("manifest mismatch");
        manifest = m;
      }
    } catch (e) { return next(String(e)); }
    RT.source = base || location.origin;
    source.textContent = "Playing from " + (base ? new URL(base).host : "this node") + (i > 0 ? " (switched after the first source failed)" : "");
    for (const t of [...video.querySelectorAll("track")]) t.remove();
    (manifest.captions || []).forEach((c, k) => video.append(el("track", { kind: "captions", srclang: c.lang, label: c.label || c.lang,
      src: mediaURL(base, ch, vid, c.path), default: k === 0 })));
    if (manifest.thumbnail) video.poster = mediaURL(base, ch, vid, manifest.thumbnail);
    const onFatal = (why) => next(why);
    hls = attach(video, mediaURL(base, ch, vid, manifest.master), false, onFatal);
    if (hls === undefined) { // no MSE and no native HLS: the progressive MP4
      hls = null;
      video.src = mediaURL(base, ch, vid, manifest.mp4);
      video.onerror = () => onFatal("mp4 error");
    }
    if (resumeAt || resume) video.addEventListener("loadedmetadata", () => {
      if (resumeAt) video.currentTime = resumeAt;
      if (resume) video.play().catch(() => {});
    }, { once: true });
    overlay.textContent = "";
  };
  video.addEventListener("waiting", () => (RT.state = "buffering"));
  video.addEventListener("playing", () => { RT.state = "playing"; overlay.textContent = ""; });
  video.addEventListener("pause", () => (RT.state = "paused"));
  video.addEventListener("ended", () => (RT.state = "ended"));
  // A stall that lasts (a source that went away without an error) also moves to the next one.
  video.addEventListener("waiting", () => { clearTimeout(stallTimer); stallTimer = setTimeout(() => { if (RT.state === "buffering" && !video.paused) next("stalled"); }, 8000); });
  video.addEventListener("playing", () => clearTimeout(stallTimer));
  RT.video = video;
  await next();
}

// --- Live ------------------------------------------------------------------------------------
const stateText = { scheduled: "Scheduled", live: "Live", reconnecting: "Reconnecting", ended: "Ended", off: "Offline" };

async function live(ch, sid) {
  RT.page = "live";
  const d = await api(`/api/live/${encodeURIComponent(ch)}/${encodeURIComponent(sid)}`);
  document.title = d.title + " · RayTube";
  const video = el("video", { controls: true, playsinline: true, muted: true, autoplay: true });
  const overlay = el("div", { class: "overlay" });
  const badge = el("span", { class: "state" });
  const info = el("div", { class: "source" });
  const chatBox = chatPanel(ch, sid, d.chat);
  render(el("div", { class: "watch" + (chatBox ? "" : " solo") },
    el("div", {}, el("div", { class: "player" }, video, overlay),
      el("div", { class: "meta" }, el("h1", {}, d.title, badge),
        el("a", { class: "ch", href: "/c/" + ch, text: d.profile ? `${d.profile.name} @${d.profile.handle}` : ch })), info),
    chatBox ? chatBox.node : null));
  RT.video = video;
  let hls = null, state = "";
  const src = `/live/${encodeURIComponent(ch)}/${encodeURIComponent(sid)}/index.m3u8`;
  const play = () => {
    if (hls) return;
    hls = attach(video, src, true, (why, h) => {
      // The stream may be between a publisher drop and its reconnect: retry quietly.
      RT.error = why;
      if (h) h.destroy();
      hls = null;
      if (state === "live" || state === "reconnecting") setTimeout(play, 2000);
    });
    RT.hls = hls;
    if (hls === undefined) { hls = null; overlay.textContent = "This browser can't play live HLS."; }
    if (hls) setInterval(() => { if (hls && hls.latency != null) { RT.latency = hls.latency; info.textContent = `About ${hls.latency.toFixed(1)} s behind live`; } }, 1000);
  };
  const setState = (s, extra) => {
    const was = state;
    state = s; RT.state = s;
    // After a publisher reconnect the server starts a fresh HLS session: start over with it
    // rather than waiting for the old one to time out.
    if (s === "live" && was === "reconnecting" && hls) { hls.destroy(); hls = null; }
    badge.textContent = stateText[s] || s;
    badge.className = "state " + s;
    if (s === "live") { overlay.textContent = ""; play(); }
    else if (s === "reconnecting") overlay.textContent = "The creator's connection dropped. Reconnecting…";
    else if (s === "scheduled") overlay.textContent = d.scheduled ? "Starts " + new Date(d.scheduled).toLocaleString() : "Starting soon";
    else if (s === "ended") {
      if (hls) { hls.destroy(); hls = null; }
      overlay.textContent = "The stream has ended.";
      if (extra && extra.replay_video) { RT.replay = extra.replay_video; info.replaceChildren(el("a", { class: "replay", href: `/w/${ch}/${extra.replay_video}`, text: "Watch the replay" })); }
      else if (d.replay !== false) info.textContent = "A replay will appear here once it's ready.";
    }
  };
  video.addEventListener("waiting", () => { if (state === "live") overlay.textContent = "Buffering…"; });
  video.addEventListener("playing", () => { if (state === "live") overlay.textContent = ""; });
  setState(d.state, d);
  // State and chat share one event stream, which the browser reconnects by itself and resumes
  // from the last message it saw.
  const es = new EventSource(`/chat/${encodeURIComponent(ch)}/${encodeURIComponent(sid)}/events`);
  es.addEventListener("state", (e) => { const s = JSON.parse(e.data); if (s.state && (s.state !== state || (s.state === "ended" && s.replay_video))) setState(s.state, s); if (chatBox) chatBox.setMode(s.chat && s.chat.mode); });
  es.addEventListener("message", (e) => chatBox && chatBox.add(JSON.parse(e.data)));
  es.onerror = () => chatBox && chatBox.offline();
  es.onopen = () => chatBox && chatBox.online();
}

// --- Chat ------------------------------------------------------------------------------------
function chatPanel(ch, sid, cfg) {
  if (!cfg || cfg.mode === "off") return null;
  const msgs = el("div", { class: "msgs", role: "log", "aria-live": "polite" });
  const note = el("div", { class: "note" });
  const name = el("input", { class: "name", maxlength: 24, placeholder: "Chat name", "aria-label": "Chat name", autocomplete: "nickname" });
  const input = el("input", { maxlength: 300, placeholder: "Say something", "aria-label": "Chat message" });
  const send = el("button", { type: "submit", text: "Send" });
  const form = el("form", { onsubmit: (e) => { e.preventDefault(); post(); } }, name, input, send);
  const node = el("section", { class: "chat", "aria-label": "Live chat" }, el("header", { text: "Live chat" }), msgs, form, note);
  const byseq = new Map();
  const key = "raytube.chat." + location.host;
  let mode = cfg.mode;
  const me = () => { try { return JSON.parse(localStorage.getItem(key) || "null"); } catch { return null; } };
  const setMode = (m) => {
    if (m) mode = m;
    const canWrite = mode === "registered" || mode === "approved" || mode === "guest";
    form.hidden = !canWrite;
    const who = me();
    name.hidden = !!who || mode === "guest";
    note.textContent = !canWrite ? "Chat is read-only." : who ? `Chatting as ${who.handle}.` :
      mode === "guest" ? "You can chat as a guest." : "Pick a chat name to join in. It's only for this node and needs no account.";
    if (mode === "approved" && canWrite) note.textContent += " The creator approves who can write.";
  };
  const add = (m) => {
    if (m.deletes) { const n = byseq.get(m.deletes); if (n) n.remove(); return; }
    if (byseq.has(m.seq)) return;
    const n = el("div", { class: "msg " + (m.role || "") }, el("b", { text: m.handle || "" }), m.text);
    byseq.set(m.seq, n);
    const stick = msgs.scrollTop + msgs.clientHeight >= msgs.scrollHeight - 30;
    msgs.append(n);
    while (msgs.children.length > 300) { const f = msgs.firstChild; byseq.forEach((v, k) => v === f && byseq.delete(k)); f.remove(); }
    if (stick) msgs.scrollTop = msgs.scrollHeight;
  };
  const sys = (t) => { msgs.append(el("div", { class: "msg sys", text: t })); msgs.scrollTop = msgs.scrollHeight; };
  async function register() {
    let handle = "";
    if (mode !== "guest") {
      handle = name.value.trim().toLowerCase();
      if (!/^[a-z0-9_]{3,24}$/.test(handle)) { sys("Pick a chat name of 3 to 24 lowercase letters, digits or _."); name.focus(); return null; }
    }
    note.textContent = "Checking you're not a spam bot (a few seconds of work in your browser)…";
    const c = await (await fetch("/chat/challenge", { credentials: "omit" })).json();
    const solution = await pow(c.challenge, c.bits);
    const r = await fetch("/chat/register", { method: "POST", credentials: "omit", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ handle, guest: mode === "guest", challenge: c.challenge, solution }) });
    const j = await r.json();
    if (!r.ok) { sys(j.message || "Couldn't register."); setMode(); return null; }
    localStorage.setItem(key, JSON.stringify(j));
    setMode();
    return j;
  }
  async function post() {
    const text = input.value.trim();
    if (!text) return;
    send.disabled = true;
    try {
      let who = me() || (await register());
      if (!who) return;
      let r = await fetch(`/chat/${encodeURIComponent(ch)}/${encodeURIComponent(sid)}/messages`, { method: "POST", credentials: "omit",
        headers: { "Content-Type": "application/json" }, body: JSON.stringify({ token: who.token, text }) });
      if (r.status === 401 || r.status === 403) {
        const j = await r.json().catch(() => ({}));
        if (j.code === "no_identity") { localStorage.removeItem(key); setMode(); sys(j.message || "Pick a chat name first."); return; }
        sys(j.message || "You can't write here right now.");
        return;
      }
      if (!r.ok) { const j = await r.json().catch(() => ({})); sys(j.message || "Not sent."); return; }
      input.value = "";
    } catch (e) { sys("Not sent: " + e.message); } finally { send.disabled = false; }
  }
  setMode();
  return { node, add, setMode, offline: () => (note.textContent = "Reconnecting to chat…"), online: () => setMode() };
}

// Proof of work for chat registration: find s with SHA-256(challenge+":"+s) starting with
// `bits` zero bits. Pure JS so it works on plain-HTTP onion and LAN addresses, in slices so the
// page stays responsive.
async function pow(challenge, bits) {
  for (let n = 0; ; ) {
    const end = n + 20000;
    for (; n < end; n++) {
      const h = sha256(challenge + ":" + n.toString(36));
      if (bits <= 32 ? h[0] >>> (32 - bits) === 0 : h[0] === 0 && h[1] >>> (64 - bits) === 0) return n.toString(36);
    }
    await new Promise((r) => setTimeout(r));
  }
}
const K = new Uint32Array([0x428a2f98,0x71374491,0xb5c0fbcf,0xe9b5dba5,0x3956c25b,0x59f111f1,0x923f82a4,0xab1c5ed5,0xd807aa98,0x12835b01,0x243185be,0x550c7dc3,0x72be5d74,0x80deb1fe,0x9bdc06a7,0xc19bf174,0xe49b69c1,0xefbe4786,0x0fc19dc6,0x240ca1cc,0x2de92c6f,0x4a7484aa,0x5cb0a9dc,0x76f988da,0x983e5152,0xa831c66d,0xb00327c8,0xbf597fc7,0xc6e00bf3,0xd5a79147,0x06ca6351,0x14292967,0x27b70a85,0x2e1b2138,0x4d2c6dfc,0x53380d13,0x650a7354,0x766a0abb,0x81c2c92e,0x92722c85,0xa2bfe8a1,0xa81a664b,0xc24b8b70,0xc76c51a3,0xd192e819,0xd6990624,0xf40e3585,0x106aa070,0x19a4c116,0x1e376c08,0x2748774c,0x34b0bcb5,0x391c0cb3,0x4ed8aa4a,0x5b9cca4f,0x682e6ff3,0x748f82ee,0x78a5636f,0x84c87814,0x8cc70208,0x90befffa,0xa4506ceb,0xbef9a3f7,0xc67178f2]);
function sha256(str) { // ASCII input only (challenges and base-36 numbers)
  const l = str.length, nb = ((l + 9 + 63) >> 6) << 6, w = new Uint32Array(64), m = new Uint8Array(nb);
  for (let i = 0; i < l; i++) m[i] = str.charCodeAt(i);
  m[l] = 0x80;
  const bitsLen = l * 8;
  m[nb - 4] = bitsLen >>> 24; m[nb - 3] = bitsLen >>> 16; m[nb - 2] = bitsLen >>> 8; m[nb - 1] = bitsLen;
  let h0=0x6a09e667,h1=0xbb67ae85,h2=0x3c6ef372,h3=0xa54ff53a,h4=0x510e527f,h5=0x9b05688c,h6=0x1f83d9ab,h7=0x5be0cd19;
  for (let o = 0; o < nb; o += 64) {
    for (let i = 0; i < 16; i++) w[i] = (m[o+4*i] << 24) | (m[o+4*i+1] << 16) | (m[o+4*i+2] << 8) | m[o+4*i+3];
    for (let i = 16; i < 64; i++) {
      const a = w[i-15], b = w[i-2];
      const s0 = ((a>>>7)|(a<<25)) ^ ((a>>>18)|(a<<14)) ^ (a>>>3), s1 = ((b>>>17)|(b<<15)) ^ ((b>>>19)|(b<<13)) ^ (b>>>10);
      w[i] = (w[i-16] + s0 + w[i-7] + s1) | 0;
    }
    let a=h0,b=h1,c=h2,d=h3,e=h4,f=h5,g=h6,h=h7;
    for (let i = 0; i < 64; i++) {
      const S1 = ((e>>>6)|(e<<26)) ^ ((e>>>11)|(e<<21)) ^ ((e>>>25)|(e<<7)), ch = (e & f) ^ (~e & g);
      const t1 = (h + S1 + ch + K[i] + w[i]) | 0;
      const S0 = ((a>>>2)|(a<<30)) ^ ((a>>>13)|(a<<19)) ^ ((a>>>22)|(a<<10)), mj = (a & b) ^ (a & c) ^ (b & c);
      const t2 = (S0 + mj) | 0;
      h=g; g=f; f=e; e=(d+t1)|0; d=c; c=b; b=a; a=(t1+t2)|0;
    }
    h0=(h0+a)|0; h1=(h1+b)|0; h2=(h2+c)|0; h3=(h3+d)|0; h4=(h4+e)|0; h5=(h5+f)|0; h6=(h6+g)|0; h7=(h7+h)|0;
  }
  return new Uint32Array([h0,h1,h2,h3,h4,h5,h6,h7]);
}
window.RT.sha256hex = (s) => [...sha256(s)].map((x) => x.toString(16).padStart(8, "0")).join("");

// --- Router -----------------------------------------------------------------------------------
const parts = location.pathname.split("/").filter(Boolean).map(decodeURIComponent);
const route = parts[0] === "w" && parts.length === 3 ? watch(parts[1], parts[2])
  : parts[0] === "l" && parts.length === 3 ? live(parts[1], parts[2])
  : parts[0] === "c" && parts.length === 2 ? channel(parts[1])
  : parts[0] === "search" ? search() : home();
route.catch(fail);
if (!RT.page) fetch("/api/home", { credentials: "omit" }).then((r) => r.json()).then((d) => (document.getElementById("node").textContent = d.node ? "Node " + d.node + " · " : "")).catch(() => {});
})();
