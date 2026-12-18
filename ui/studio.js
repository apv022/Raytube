// RayTube Studio: the creator's and operator's pages. It reaches only this app's own studio
// routes (the Sol actions and a few upload/preview endpoints), which the public listener never
// serves. Everything from the server is put in the page as text, never as HTML.
import { toast } from "./kit/kit.js";

const main = document.getElementById("main");
const shell = document.querySelector("sol-app-shell");

function el(tag, attrs, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k === "class") e.className = v;
    else if (k === "text") e.textContent = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else if (k === "value") e.value = v;
    else e.setAttribute(k, v === true ? "" : String(v));
  }
  for (const k of kids.flat()) if (k != null) e.append(k instanceof Node ? k : document.createTextNode(String(k)));
  return e;
}
const icon = (name) => el("sol-icon", { name });

// act calls one of RayTube's declared Sol actions.
async function act(name, args = {}) {
  const r = await fetch("api/studio-action/raytube." + name, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(args), credentials: "same-origin",
  });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error((j.error && j.error.message) || j.message || r.statusText);
  return j;
}
const fail = (e) => toast(e.message || String(e), { kind: "error" });

const bytes = (n) => {
  n = Number(n || 0);
  if (n < 1024) return n + " B";
  const u = ["KB", "MB", "GB", "TB"];
  let i = -1;
  do { n /= 1024; i++; } while (n >= 1024 && i < u.length - 1);
  return n.toFixed(n < 10 ? 1 : 0) + " " + u[i];
};
const dur = (s) => { s = Math.round(s || 0); return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`; };
const when = (t) => (t ? new Date(t).toLocaleString() : "");
const field = (label, input) => el("label", { class: "field" }, el("span", { text: label }), input);
const select = (opts, value) => el("select", {}, opts.map(([v, t]) => el("option", { value: v, selected: v === value, text: t })));
const pill = (s) => el("span", { class: "pill " + s, text: s });
const localInput = (t) => { if (!t) return ""; const d = new Date(t); d.setMinutes(d.getMinutes() - d.getTimezoneOffset()); return d.toISOString().slice(0, 16); };
const fromLocal = (v) => (v ? new Date(v).toISOString() : "");

let settings = {}, channels = [];
async function loadBase() {
  [settings, channels] = await Promise.all([act("settings"), act("channels")]);
  channels = channels || [];
}
const publicBase = () => (settings.public_url || "").replace(/\/+$/, "");
const watchURL = (ch, v) => publicBase() ? `${publicBase()}/w/${ch}/${v}` : "";
const liveURL = (ch, s) => publicBase() ? `${publicBase()}/l/${ch}/${s}` : "";
function needChannel() {
  if (channels.length) return null;
  return el("div", { class: "card stack" }, el("p", { text: "Make a channel first. Its key stays on this device; its ID never changes, even if you move it to another node." }),
    el("a", { class: "primary", href: "#channels", role: "button", text: "Make a channel" }));
}
const channelPicker = () => select(channels.map((c) => [c.id, `${c.name} @${c.handle}`]), channels[0] && channels[0].id);

// --- Videos -------------------------------------------------------------------------------
async function videosPage() {
  const list = el("div", { class: "list" });
  main.replaceChildren(el("h1", { text: "Videos" }), needChannel() || el("div", { class: "row" },
    el("a", { class: "primary", role: "button", href: "#upload" }, icon("upload"), "Upload")), list);
  const draw = async () => {
    const vs = (await act("videos")) || [];
    list.replaceChildren(...(vs.length ? vs : [null]).map((v) => v ? videoRow(v, draw) : el("p", { class: "muted card", text: "No videos yet." })));
  };
  await draw();
  return draw;
}
function videoRow(v, redraw) {
  const thumb = v.status === "ready" ? el("img", { src: `preview/${v.id}/thumb.jpg`, alt: "", loading: "lazy", onerror: (e) => e.target.replaceWith(el("div", { class: "ph" })) }) : el("div", { class: "ph" });
  const status = v.status === "processing" ? `processing ${Math.round((v.progress || 0) * 100)}%` : v.status;
  const sched = v.publish_at && new Date(v.publish_at) > new Date() ? ` · publishes ${when(v.publish_at)}` : "";
  const url = v.status === "ready" && v.visibility !== "private" ? watchURL(v.channel, v.id) : "";
  return el("div", { class: "vrow", "data-item": true },
    thumb,
    el("div", {}, el("div", { class: "t", text: v.title }),
      el("div", { class: "muted" }, pill(v.status), " ", status === v.status ? "" : status, ` · ${v.visibility} · ${dur(v.duration)} · ${bytes(v.bytes || v.src_bytes)}${sched}`,
        v.kind === "replay" ? " · livestream replay" : ""),
      v.error ? el("div", { class: "muted", text: v.error }) : null,
      url ? el("a", { href: url, target: "_blank", rel: "noopener", class: "mono", text: url }) : null),
    el("div", { class: "act row" },
      el("button", { class: "plain", onclick: () => editVideo(v, redraw) }, icon("edit"), "Edit"),
      v.status === "failed" ? el("button", { class: "plain", onclick: () => act("video.retry", { video: v.id }).then(redraw, fail) }, icon("refresh"), "Retry") : null));
}
function editVideo(v, redraw) {
  const title = el("input", { value: v.title, maxlength: 200 });
  const desc = el("textarea", { maxlength: 5000 }); desc.value = v.description || "";
  const vis = select([["public", "Public"], ["unlisted", "Unlisted (anyone with the link)"], ["private", "Private (only here)"]], v.visibility);
  const at = el("input", { type: "datetime-local", value: localInput(v.publish_at) });
  const lang = el("input", { value: "en", maxlength: 12, class: "w-6" });
  const label = el("input", { value: "English", maxlength: 40 });
  const cap = el("input", { type: "file", accept: ".vtt,.srt,text/vtt" });
  const thumb = el("input", { type: "file", accept: "image/jpeg,image/png,image/webp" });
  const preview = v.status === "ready" ? el("video", { class: "preview", controls: true, playsinline: true, preload: "metadata", poster: `preview/${v.id}/thumb.jpg` }) : null;
  const player = preview && attachHLS(preview, `preview/${v.id}/master.m3u8`);
  const dlg = el("sol-dialog", { heading: "Edit video" },
    el("div", { class: "dlg-body" }, preview,
      field("Title", title), field("Description", desc), field("Visibility", vis),
      field("Publish at (leave empty to publish when ready)", at),
      el("h3", { text: "Captions" }),
      el("p", { class: "muted", text: (v.captions || []).length ? "Has: " + v.captions.map((c) => c.label || c.lang).join(", ") : "None yet." }),
      el("div", { class: "row" }, field("Language", lang), field("Label", label)), field("WebVTT or SRT file", cap),
      el("button", { type: "button", onclick: async () => {
        if (!cap.files[0]) return toast("Choose a caption file first.", { kind: "error" });
        const r = await fetch(`api/caption/${v.id}?lang=${encodeURIComponent(lang.value)}&label=${encodeURIComponent(label.value)}`, { method: "POST", body: cap.files[0] });
        if (r.ok) toast("Captions added."); else fail(new Error((await r.json().catch(() => ({}))).message || r.statusText));
      } }, "Add captions"),
      el("h3", { text: "Thumbnail" }), field("JPEG, PNG or WebP", thumb),
      el("button", { type: "button", onclick: async () => {
        if (!thumb.files[0]) return toast("Choose an image first.", { kind: "error" });
        const r = await fetch(`api/thumb/${v.id}`, { method: "POST", body: thumb.files[0] });
        if (r.ok) toast("Thumbnail set."); else fail(new Error((await r.json().catch(() => ({}))).message || r.statusText));
      } }, "Set thumbnail")),
    el("div", { class: "dlg-actions" },
      el("button", { class: "danger", onclick: async () => {
        if (!confirm(`Delete "${v.title}"? Its files go, and mirrors are told to drop their copies.`)) return;
        try { await act("video.delete", { video: v.id }); dlg.close(); redraw(); toast("Deleted."); } catch (e) { fail(e); }
      } }, icon("trash"), "Delete"),
      el("span", { class: "grow" }),
      el("button", { onclick: () => { dlg.close(); } }, "Cancel"),
      el("button", { class: "primary", onclick: async () => {
        try {
          const args = { video: v.id, title: title.value, description: desc.value, visibility: vis.value };
          if (at.value) args.publish_at = fromLocal(at.value); else if (v.publish_at) args.clear_schedule = true;
          await act("video.update", args); dlg.close(); redraw(); toast("Saved.");
        } catch (e) { fail(e); }
      } }, "Save")));
  document.body.append(dlg);
  dlg.addEventListener("close", () => {
    player?.destroy();
    preview?.pause();
    dlg.remove();
  }, { once: true });
  dlg.show();
}
function attachHLS(video, src) {
  if (window.Hls && Hls.isSupported()) { const h = new Hls(); h.loadSource(src); h.attachMedia(video); return h; }
  if (video.canPlayType("application/vnd.apple.mpegurl")) video.src = src;
  return null;
}

// --- Upload -------------------------------------------------------------------------------
function uploadPage() {
  const need = needChannel();
  if (need) return main.replaceChildren(el("h1", { text: "Upload" }), need);
  const file = el("input", { type: "file", accept: "video/*,audio/*,.mkv,.mov,.mp4,.webm", required: true });
  const ch = channelPicker();
  const title = el("input", { maxlength: 120, required: true, placeholder: "Title" });
  const desc = el("textarea", { maxlength: 5000 });
  const vis = select([["public", "Public"], ["unlisted", "Unlisted (anyone with the link)"], ["private", "Private (only here)"]], "public");
  const at = el("input", { type: "datetime-local" });
  const bar = el("progress", { "aria-label": "Upload progress", max: 1, value: 0, hidden: true });
  const note = el("p", { role: "status", class: "muted", text: "Upload originals you made or have the right to share. The node checks and transcodes the file before publishing. Check sandbox availability in Node and settings." });
  const go = el("button", { class: "primary large", type: "submit" }, icon("upload"), "Upload");
  const cancel = el("button", { type: "button", hidden: true }, "Cancel upload");
  file.addEventListener("change", () => { if (!title.value && file.files[0]) title.value = file.files[0].name.replace(/\.[^.]+$/, ""); });
  const form = el("form", { class: "card stack", onsubmit: (e) => {
    e.preventDefault();
    const f = file.files[0];
    if (!f || go.disabled) return;
    const q = new URLSearchParams({ channel: ch.value, title: title.value, description: desc.value, visibility: vis.value });
    if (at.value) q.set("publish_at", fromLocal(at.value));
    const x = new XMLHttpRequest();
    x.open("POST", "api/upload?" + q);
    const busy = (active) => {
      for (const control of [file, ch, title, desc, vis, at, go]) control.disabled = active;
      bar.hidden = cancel.hidden = !active;
    };
    busy(true);
    bar.value = 0;
    note.textContent = "Starting upload…";
    cancel.onclick = () => x.abort();
    x.upload.onload = () => {
      cancel.hidden = true;
      note.textContent = "Sent. Waiting for the node…";
    };
    x.onabort = () => {
      busy(false);
      note.textContent = "Transfer stopped. If the file finished sending, check Videos before retrying.";
      go.focus();
    };
    x.onloadend = () => { busy(false); cancel.onclick = null; };
    x.upload.onprogress = (ev) => { if (ev.lengthComputable) { bar.value = ev.loaded / ev.total; note.textContent = `Uploading ${bytes(ev.loaded)} of ${bytes(ev.total)}…`; } };
    x.onload = () => {
      let j = {}; try { j = JSON.parse(x.responseText); } catch {}
      if (x.status >= 300) { note.textContent = (j.error && j.error.message) || j.message || "Upload failed."; return; }
      toast("Uploaded. Transcoding now.");
      location.hash = "#videos";
    };
    x.onerror = () => { note.textContent = "Upload failed: the connection dropped."; };
    x.send(f);
  } }, field("Video file", file), field("Channel", ch), field("Title", title), field("Description", desc),
    field("Visibility", vis), field("Publish at (optional)", at), bar, note, cancel, go);
  main.replaceChildren(el("h1", { text: "Upload" }), form);
}

// --- Live control room --------------------------------------------------------------------
async function livePage() {
  const need = needChannel();
  const box = el("div", { class: "stack" });
  main.replaceChildren(el("h1", { text: "Live" }), need || box);
  if (need) return;
  const st = await act("status");
  const ingest = el("div", { class: "card stack" });
  if (!settings.live_ingest) {
    const addr = el("input", { value: settings.rtmp_listen || "127.0.0.1:1935" });
    ingest.append(el("p", { text: "Live ingest is off. Turning it on starts mediamtx and opens an RTMP port for OBS. Keep it on loopback unless you publish it on purpose." }),
      field("RTMP address", addr),
      el("button", { class: "primary", onclick: async () => {
        try { settings = await act("settings.update", { live_ingest: true, rtmp_listen: addr.value }); toast("Live ingest is on."); livePage(); } catch (e) { fail(e); }
      } }, "Turn on live ingest"));
  } else {
    const l = st.live || {};
    ingest.append(el("div", { class: "row" }, el("b", { class: "grow", text: "Ingest" }), pill(l.running ? "live" : "failed"),
      el("button", { class: "plain", onclick: async () => { try { settings = await act("settings.update", { live_ingest: false }); livePage(); } catch (e) { fail(e); } } }, "Turn off")),
    el("div", { class: "muted", text: l.running ? `mediamtx ${l.version} taking RTMP on ${l.rtmp}` : l.error || "Not running" }));
  }
  const ch = channelPicker();
  const title = el("input", { placeholder: "Stream title", maxlength: 200 });
  const vis = select([["public", "Public"], ["unlisted", "Unlisted"]], "public");
  const at = el("input", { type: "datetime-local" });
  const replay = el("input", { type: "checkbox", role: "switch", checked: true });
  const chat = select([["registered", "Anyone with a chat name"], ["guest", "Guests too (no name)"], ["approved", "Only people I approve"], ["read_only", "Read-only"], ["off", "Off"]], "registered");
  const slow = el("input", { type: "number", min: 0, max: 600, value: 2 });
  const created = el("div");
  const createForm = el("form", { class: "card stack", onsubmit: async (e) => {
    e.preventDefault();
    try {
      const args = { channel: ch.value, title: title.value || "Livestream", visibility: vis.value, replay: replay.checked,
        chat: { mode: chat.value, slow_seconds: Number(slow.value) || 0 } };
      if (at.value) args.scheduled = fromLocal(at.value);
      const out = await act("stream.create", args);
      created.replaceChildren(keyBox(out));
      drawStreams();
    } catch (err) { fail(err); }
  } }, el("b", { text: "New stream" }), field("Channel", ch), field("Title", title), field("Visibility", vis),
    field("Scheduled for (optional)", at), el("label", { class: "row" }, replay, "Record and publish a replay when it ends"),
    field("Who can chat", chat), field("Slow mode: seconds between one person's messages", slow),
    el("button", { class: "primary", type: "submit" }, icon("plus"), "Create stream"), created);
  const streams = el("div", { class: "stack" });
  box.append(ingest, createForm, el("h2", { text: "Streams" }), streams);
  const drawStreams = async () => {
    const ss = ((await act("streams")) || []).sort((a, b) => (b.created || "").localeCompare(a.created || ""));
    streams.replaceChildren(...(ss.length ? ss.map(streamCard) : [el("p", { class: "muted", text: "No streams yet." })]));
  };
  await drawStreams();
  return drawStreams;
}
function keyBox(out) {
  return el("div", { class: "secret stack" },
    el("b", { text: "OBS settings (the key is shown only now)" }),
    el("div", {}, "Service: Custom. Server: ", el("span", { class: "mono", text: out.server })),
    el("div", {}, "Stream key: ", el("span", { class: "mono", text: out.stream_key })),
    el("div", { class: "muted", text: "Use a keyframe interval of 2 s. Anyone with the key can stream as you: rotate it if it leaks." }),
    el("button", { class: "plain", onclick: () => navigator.clipboard?.writeText(out.stream_key).then(() => toast("Key copied.")) }, icon("copy"), "Copy key"));
}
function streamCard(s) {
  const h = s.health || {};
  const url = liveURL(s.channel, s.id);
  const key = el("div");
  const preview = el("video", { class: "preview", controls: true, muted: true, playsinline: true, hidden: s.state !== "live" });
  if (s.state === "live") attachHLS(preview, `preview-live/${s.id}/index.m3u8`);
  const ended = s.state === "ended";
  return el("div", { class: "card stack", "data-stream": s.id },
    el("div", { class: "row" }, el("b", { class: "grow", text: s.title }), pill(s.state)),
    el("div", { class: "muted", text: [s.visibility, s.scheduled ? "scheduled " + when(s.scheduled) : "", s.started ? "started " + when(s.started) : "",
      ended && s.ended ? "ended " + when(s.ended) : "", s.replay ? "replay on" : "no replay", "chat " + (s.chat && s.chat.mode)].filter(Boolean).join(" · ") }),
    h.online ? el("dl", { class: "kv" }, el("dt", { text: "Bitrate" }), el("dd", { text: `${h.kbps} kb/s` }),
      el("dt", { text: "Tracks" }), el("dd", { text: (h.tracks || []).join(", ") }),
      el("dt", { text: "Watching" }), el("dd", { text: String(h.readers) }),
      el("dt", { text: "Reconnects" }), el("dd", { text: String(h.reconnects) }),
      el("dt", { text: "Frame errors" }), el("dd", { text: String(h.frame_errors) })) : null,
    preview,
    url ? el("a", { href: url, target: "_blank", rel: "noopener", class: "mono", text: url }) : null,
    s.replay_video ? el("a", { href: "#videos", text: "Replay saved as a video" }) : null,
    ended ? null : el("div", { class: "row" },
      el("button", { onclick: async () => { try { key.replaceChildren(keyBox(await act("stream.rotate_key", { stream: s.id }))); } catch (e) { fail(e); } } }, icon("refresh"), "New key"),
      el("button", { onclick: async () => { try { await act("stream.revoke_key", { stream: s.id }); toast("Key revoked. Nobody can stream until you make a new one."); } catch (e) { fail(e); } } }, icon("lock"), "Revoke key"),
      el("button", { class: "danger", onclick: async () => { if (!confirm("End this stream for everyone?")) return; try { await act("stream.stop", { stream: s.id }); toast("Stream ended."); route(); } catch (e) { fail(e); } } }, "End stream")),
    ended ? el("button", { class: "plain", onclick: async () => { if (!confirm("Delete this stream and its chat?")) return; try { await act("stream.delete", { stream: s.id }); route(); } catch (e) { fail(e); } } }, icon("trash"), "Delete") : null,
    key);
}

// --- Channels -----------------------------------------------------------------------------
async function channelsPage() {
  const handle = el("input", { placeholder: "handle", maxlength: 30, pattern: "[a-z0-9_]{2,30}", required: true });
  const name = el("input", { placeholder: "Name", maxlength: 80, required: true });
  const desc = el("textarea", { maxlength: 2000 });
  const form = el("form", { class: "card stack", onsubmit: async (e) => {
    e.preventDefault();
    try { await act("channel.create", { handle: handle.value, name: name.value, description: desc.value }); await loadBase(); toast("Channel made."); channelsPage(); } catch (err) { fail(err); }
  } }, el("b", { text: "New channel" }), el("p", { class: "muted", text: "A handle is unique on this node only. Viewers never need an account; your Sol profile is never published." }),
    field("Handle", handle), field("Name", name), field("About", desc), el("button", { class: "primary", type: "submit" }, "Make channel"));
  main.replaceChildren(el("h1", { text: "Channels" }), ...channels.map(channelCard), form);
}
function channelCard(c) {
  const name = el("input", { value: c.name, maxlength: 80 });
  const desc = el("textarea", { maxlength: 2000 }); desc.value = c.description || "";
  const eps = el("textarea", { placeholder: "https://mirror.example or http://….onion, one a line" }); eps.value = (c.endpoints || []).join("\n");
  const index = el("input", { type: "checkbox", role: "switch", checked: !!c.index });
  const pub = publicBase() ? `${publicBase()}/c/${c.id}` : "";
  return el("div", { class: "card stack" },
    el("div", { class: "row" }, el("b", { class: "grow", text: `${c.name} @${c.handle}` }), el("span", { class: "muted", text: `catalog #${c.seq}` })),
    el("div", { class: "mono", text: c.id }),
    pub ? el("div", {}, "Follow link: ", el("a", { class: "mono", href: pub, target: "_blank", rel: "noopener", text: pub })) :
      el("p", { class: "muted", text: "Set a public address under Node and settings to get a follow link." }),
    field("Name", name), field("About", desc),
    field("Other places that serve this channel (listed in its signed catalog so players can switch)", eps),
    el("label", { class: "row" }, index, "List this channel in index peers' search"),
    el("div", { class: "row" },
      el("button", { class: "primary", onclick: async () => {
        try {
          await act("channel.update", { channel: c.id, name: name.value, description: desc.value, index: index.checked,
            endpoints: eps.value.split(/\s+/).filter(Boolean) });
          await loadBase(); toast("Saved and re-signed.");
        } catch (e) { fail(e); }
      } }, "Save"),
      el("button", { onclick: async () => {
        const path = prompt("Export to which new file on this node? (an absolute path; it holds the channel's private key)");
        if (!path) return;
        try { await act("channel.export", { channel: c.id, path }); toast("Exported. Keep that file safe."); } catch (e) { fail(e); }
      } }, icon("download"), "Export to move")));
}

// --- Following and mirrors ----------------------------------------------------------------
async function followingPage() {
  const ref = el("input", { placeholder: "Follow link, e.g. http://….onion/c/rt1…", required: true });
  const mirror = el("input", { type: "checkbox", role: "switch" });
  const cap = el("input", { type: "number", min: 0, placeholder: "no limit" });
  const list = el("div", { class: "stack" });
  const form = el("form", { class: "card stack", onsubmit: async (e) => {
    e.preventDefault();
    try {
      const args = { ref: ref.value.trim(), mirror: mirror.checked };
      if (cap.value) args.max_bytes = Math.round(Number(cap.value) * 1e9);
      await act("follow", args); ref.value = ""; toast(mirror.checked ? "Following and mirroring." : "Following."); draw();
    } catch (err) { fail(err); }
  } }, el("b", { text: "Follow a channel" }), field("Link", ref),
    el("label", { class: "row" }, mirror, "Mirror it: keep verified copies here and serve them if its origin goes down"),
    field("Mirror space limit in GB", cap), el("button", { class: "primary", type: "submit" }, "Follow"));
  main.replaceChildren(el("h1", { text: "Following and mirrors" }), form, list);
  const draw = async () => {
    const rs = (await act("remotes")) || [];
    list.replaceChildren(...(rs.length ? rs : [null]).map((r) => r ? el("div", { class: "card stack" },
      el("div", { class: "row" }, el("b", { class: "grow", text: r.name ? `${r.name} @${r.handle}` : r.channel }),
        r.mirror ? pill("mirror") : null, r.indexed && !r.follow ? pill("from index") : null),
      el("div", { class: "muted", text: `${r.mirror ? bytes(r.bytes) + " mirrored · " : ""}synced ${when(r.last_sync) || "not yet"}${r.last_error ? " · " + r.last_error : ""}` }),
      el("div", { class: "mono", text: (r.sources || []).join(" ") }),
      el("div", { class: "row" },
        r.mirror ? el("button", { onclick: () => act("unfollow", { channel: r.channel, keep_follow: true }).then(draw, fail) }, "Stop mirroring") : null,
        el("button", { class: "danger", onclick: () => act("unfollow", { channel: r.channel }).then(draw, fail) }, "Unfollow"))) :
      el("p", { class: "muted", text: "Not following anyone yet." })));
  };
  await draw();
  return draw;
}

// --- Node and settings --------------------------------------------------------------------
async function nodePage() {
  const st = await act("status");
  const s = settings;
  const inp = (k, attrs = {}) => el("input", { value: s[k] ?? "", ...attrs });
  const name = inp("node_name"), listen = inp("public_listen", { placeholder: "127.0.0.1:8080" }), url = inp("public_url", { placeholder: "http://….onion" });
  const gb = (k) => el("input", { type: "number", min: 0, step: "0.1", value: s[k] ? (s[k] / 1e9).toFixed(1) : "" });
  const nq = gb("node_quota_bytes"), cq = gb("channel_quota_bytes"), mu = gb("max_upload_bytes"), mm = gb("mirror_max_bytes");
  const threads = inp("job_threads", { type: "number", min: 1, max: 64 }), timeout = inp("job_timeout_minutes", { type: "number", min: 1 });
  const rend = inp("max_renditions", { type: "number", min: 1, max: 5 });
  const peers = el("textarea", {}); peers.value = (s.index_peers || []).join("\n");
  const serveIndex = el("input", { type: "checkbox", role: "switch", checked: !!s.serve_index });
  const guest = el("input", { type: "checkbox", role: "switch", checked: !!s.guest_chat });
  const sto = st.storage || {}, pub = st.public || {}, eg = st.egress || {}, ff = st.ffmpeg || {}, jobs = st.jobs || {};
  const perMin = eg.per_minute_last_hour || [];
  const peak = Math.max(1, ...perMin);
  main.replaceChildren(el("h1", { text: "Node and settings" }),
    el("div", { class: "card" }, el("dl", { class: "kv" },
      el("dt", { text: "Storage" }), el("dd", { text: `${bytes(sto.used_bytes)} used (${bytes(sto.mirrored_bytes)} mirrored) · ${bytes(sto.disk_free_bytes)} free on disk` + (sto.node_quota_bytes ? ` · node quota ${bytes(sto.node_quota_bytes)}` : "") }),
      el("dt", { text: "Media jobs" }), el("dd", { text: Object.entries(jobs).map(([k, v]) => `${v} ${k}`).join(", ") || "none" }),
      el("dt", { text: "FFmpeg" }), el("dd", { text: ff.error || `${ff.version} · ${ff.encoder}${ff.gpl_build ? " (GPL build)" : ""} · sandbox: ${ff.sandbox}` }),
      el("dt", { text: "Public listener" }), el("dd", { text: pub.open ? `serving on ${pub.listen}` : "off" }),
      el("dt", { text: "Egress" }), el("dd", { text: `${bytes(eg.total_bytes)} served in total` }))),
    el("div", { class: "card stack" }, el("b", { text: "Bytes served per minute, last hour" }),
      el("div", { class: "bars", "aria-label": "Egress per minute" }, perMin.map((n) => el("i", { style: `height:${Math.round((n / peak) * 100)}%`, title: bytes(n) }))),
      el("p", { class: "muted", text: "What you can carry depends on concurrent viewers, not followers: each viewer pulls about 3.2 Mb/s at 720p, 1.7 Mb/s at 480p and 1 Mb/s at 360p, and players step down when your upload is full. Mirrors share the load for videos." })),
    el("form", { class: "card stack", onsubmit: async (e) => {
      e.preventDefault();
      const n = (x) => (x.value === "" ? 0 : Number(x.value));
      const g = (x) => Math.round(n(x) * 1e9);
      try {
        settings = await act("settings.update", { node_name: name.value, public_listen: listen.value, public_url: url.value,
          node_quota_bytes: g(nq), channel_quota_bytes: g(cq), max_upload_bytes: g(mu), mirror_max_bytes: g(mm),
          job_threads: n(threads), job_timeout_minutes: n(timeout), max_renditions: n(rend),
          index_peers: peers.value.split(/\s+/).filter(Boolean), serve_index: serveIndex.checked, guest_chat: guest.checked });
        toast("Saved."); nodePage();
      } catch (err) { fail(err); }
    } },
      el("b", { text: "Public serving" }),
      el("p", { class: "muted", text: "The public listener serves only published media, catalogs and live chat, read-only, on loopback. Put Sol's onion publisher or your own HTTPS proxy in front of it." }),
      field("Node name", name), field("Public listener address (loopback)", listen), field("Public address people use", url),
      el("button", { type: "button", onclick: async () => {
        try { const r = await act("public.onion"); toast(r.message || "Asked Sol to publish an onion address. Approve it in your Sol inbox."); } catch (e) { fail(e); }
      } }, icon("globe"), "Publish as an onion service with Sol"),
      el("b", { text: "Limits" }),
      field("Node storage quota, GB (0 = none)", nq), field("Default channel quota, GB", cq), field("Largest upload, GB", mu), field("Mirror space, GB", mm),
      field("Transcode threads", threads), field("Job time limit, minutes", timeout), field("Renditions (1 to 5)", rend),
      el("b", { text: "Federation and chat" }),
      field("Index peers (one link a line)", peers), el("label", { class: "row" }, serveIndex, "Serve an index of channels I host and follow"),
      el("label", { class: "row" }, guest, "Allow guest chat (no chat name) where a stream asks for it"),
      el("button", { class: "primary", type: "submit" }, "Save settings")));
}

// --- Routing and live updates ---------------------------------------------------------------
const pages = { videos: videosPage, upload: uploadPage, live: livePage, channels: channelsPage, following: followingPage, node: nodePage };
let refresh = null;
async function route() {
  const id = (location.hash || "#videos").slice(1);
  const page = pages[id] || videosPage;
  for (const a of document.querySelectorAll(".nav-item")) {
    if (a.dataset.id === id) a.setAttribute("aria-current", "page"); else a.removeAttribute("aria-current");
  }
  shell?.setHeading?.(document.querySelector(`.nav-item[data-id="${id}"]`)?.textContent || "RayTube Studio");
  try { refresh = (await page()) || null; } catch (e) { main.replaceChildren(el("p", { text: "Couldn't load this page: " + e.message })); }
}
window.addEventListener("hashchange", route);
// Studio events (job progress, stream state) redraw the page that shows them, at most every 2 s.
let pending = 0;
const es = new EventSource("api/events");
for (const t of ["video", "progress", "remote", "stream", "catalog", "deleted"]) es.addEventListener(t, () => {
  if (!refresh || pending) return;
  pending = setTimeout(() => { pending = 0; if (!document.querySelector("sol-dialog")) refresh().catch(() => {}); }, 2000);
});
loadBase().then(route, (e) => main.replaceChildren(el("p", { text: "RayTube isn't answering: " + e.message })));
