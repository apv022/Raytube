// RayTube's public viewer: home, channel, search, watch and live pages. No account, no cookies,
// no third-party requests. Everything that came from a catalog or a chat is put in the page as
// text (never as HTML). Media can come from this node or, when it fails, from the channel's
// other endpoints listed in its signed catalog.
"use strict";
(() => {
const main = document.getElementById("main");
const inSol = document.body.hasAttribute("data-sol-watch");
// The owner’s session is needed only on the private origin, never on a mirror origin.
const credentials = inSol ? "same-origin" : "omit";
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
  const r = await fetch(p, { credentials });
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
const watchHref = (l) => (inSol || l.here || !l.endpoint ? "" : l.endpoint) + `/w/${l.channel}/${l.id}`;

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

// Subscriptions are origin-local viewer preferences, not a host-side or public grant.
const subscriptionKey = "raytube:subscriptions:v1";
const channelRef = (x) => typeof x === "string" && /^rt1[a-z2-7]{52}$/.test(x);
function subscriptionsRead() {
  const raw = localStorage.getItem(subscriptionKey) || "[]";
  if (raw.length > 40000) throw new Error("Saved subscriptions exceed their storage limit.");
  const data = JSON.parse(raw);
  if (!Array.isArray(data) || data.length > 128) throw new Error("Saved subscriptions are invalid.");
  return data.filter((x) => x && channelRef(x.id) && typeof x.name === "string" && x.name.length <= 160);
}
function subscriptionsWrite(rows) {
  if (rows.length > 128) throw new Error("Unfollow a channel before adding another (128 maximum).");
  localStorage.setItem(subscriptionKey, JSON.stringify(rows));
}
async function subscriptions() {
  document.title = "Following · RayTube";
  const rows = subscriptionsRead();
  const status = el("p", { role: "status" });
  const list = el("div", { class: "chips" }, rows.map((row) => {
    const item = el("p", {}, el("a", { href: "/c/" + encodeURIComponent(row.id), text: row.name }), " ",
      el("button", { type: "button", "aria-label": "Unfollow " + row.name, text: "Unfollow", onclick: () => {
        try {
          subscriptionsWrite(subscriptionsRead().filter((x) => x.id !== row.id));
          subscriptions().catch(fail);
        } catch (e) { status.textContent = e.message; }
      }}));
    return item;
  }));
  render(el("h1", { text: "Following" }),
    el("p", { class: "source" }, el("a", { href: "/watch-later", text: "Watch later" }), " · ", el("a", { href: "/playlists", text: "Playlists" })),
    el("p", { class: "muted", text: "Saved only in this viewer, with no account or sync." }), status,
    rows.length ? list : el("p", { text: "No followed channels. Open a channel and choose Follow." }));
}
function followControl(id, name) {
  const status = el("span", { role: "status" });
  const button = el("button", { type: "button", text: "Follow" });
  const update = (rows) => {
    const following = rows.some((x) => x.id === id);
    button.textContent = following ? "Unfollow" : "Follow";
    button.setAttribute("aria-pressed", String(following));
  };
  if (!channelRef(id)) return null;
  try { update(subscriptionsRead()); }
  catch (e) { button.disabled = true; status.textContent = e.message; }
  button.addEventListener("click", () => {
    try {
      const rows = subscriptionsRead();
      const without = rows.filter((x) => x.id !== id);
      const next = without.length === rows.length ? [...rows, { id, name: String(name).slice(0, 160) }] : without;
      subscriptionsWrite(next);
      update(next);
      status.textContent = "";
    } catch (e) { status.textContent = e.message; }
  });
  return el("div", {}, button, status);
}

const watchLaterKey = "raytube:watch-later:v1";
const videoRef = (x) => typeof x === "string" && /^[a-z2-7]{16}$/.test(x);
const watchLaterPath = (x) => "/w/" + encodeURIComponent(x.ch) + "/" + encodeURIComponent(x.id);
const sameVideo = (a, b) => a.ch === b.ch && a.id === b.id;
function watchLaterRead() {
  const raw = localStorage.getItem(watchLaterKey) || "[]";
  if (raw.length > 50000) throw new Error("The saved list exceeds its storage limit.");
  const rows = JSON.parse(raw);
  if (!Array.isArray(rows) || rows.length > 128) throw new Error("The saved list is invalid.");
  return rows.filter((r) => r && channelRef(r.ch) && videoRef(r.id) && typeof r.title === "string" && r.title.length <= 160);
}
function watchLaterWrite(rows) {
  if (rows.length > 128) throw new Error("Remove a video before saving another (128 maximum).");
  localStorage.setItem(watchLaterKey, JSON.stringify(rows));
}
async function watchLater() {
  document.title = "Watch later · RayTube";
  const status = el("p", { role: "status" }), rows = watchLaterRead();
  const change = (i, delta) => {
    try {
      const next = watchLaterRead(), at = next.findIndex((r) => sameVideo(r, rows[i]));
      if (at < 0) return watchLater().catch(fail);
      if (!delta) next.splice(at, 1);
      else {
        const to = at + delta;
        if (to < 0 || to >= next.length) return;
        [next[at], next[to]] = [next[to], next[at]];
      }
      watchLaterWrite(next);
      watchLater().catch(fail);
    } catch (e) { status.textContent = e.message; }
  };
  const button = (title, label, disabled, onclick) => el("button", { text: title, "aria-label": label, disabled, onclick, type: "button" });
  render(el("h1", { text: "Watch later" }), el("p", { class: "source", text: "Saved only in this viewer. Availability still depends on the video host." }), status,
    rows.length ? el("ol", {}, rows.map((r, i) => el("li", {}, el("a", { href: watchLaterPath(r), text: r.title }), " ",
      button("Up", "Move up: " + r.title, i === 0, () => change(i, -1)), " ",
      button("Down", "Move down: " + r.title, i === rows.length - 1, () => change(i, 1)), " ",
      button("Remove", "Remove: " + r.title, false, () => change(i, 0))))) : el("p", { class: "source", text: "Your list is empty." }));
}
function watchLaterControl(ch, id, title) {
  if (!channelRef(ch) || !videoRef(id)) return null;
  const ref = { ch, id, title: String(title).slice(0, 160) };
  const status = el("span", { role: "status" }), button = el("button", { type: "button", text: "Save for later" });
  const update = (rows) => {
    const saved = rows.some((x) => sameVideo(x, ref));
    button.textContent = saved ? "Remove from Watch later" : "Save for later";
    button.setAttribute("aria-pressed", String(saved));
  };
  try { update(watchLaterRead()); }
  catch (e) { button.disabled = true; status.textContent = e.message; }
  button.addEventListener("click", () => {
    try {
      const rows = watchLaterRead();
      const without = rows.filter((item) => !sameVideo(item, ref));
      const next = without.length === rows.length ? [...rows, ref] : without;
      watchLaterWrite(next);
      update(next);
      status.textContent = "";
    } catch (e) { status.textContent = e.message; }
  });
  return el("p", {}, button, " ", el("a", { href: "/watch-later", text: "Watch later" }), " ", status);
}

// Named playlists are private to this origin/profile; only stable channel and video IDs are saved.
const playlistsKey = "raytube:playlists:v1";
const playlistIDOK = (id) => typeof id === "string" && /^[a-f0-9]{24}$/.test(id);
const validEntry = (r) => r && channelRef(r.ch) && videoRef(r.id) && typeof r.title === "string" && r.title.length <= 160;
function playlistsRead() {
  const raw = localStorage.getItem(playlistsKey) || "[]";
  if (raw.length > 320000) throw new Error("Saved playlists exceed their storage limit.");
  const rows = JSON.parse(raw);
  if (!Array.isArray(rows) || rows.length > 16 || !rows.every((r) => r && playlistIDOK(r.id) &&
    typeof r.name === "string" && r.name.trim() === r.name && r.name.length > 0 && r.name.length <= 60 &&
    Array.isArray(r.videos) && r.videos.length <= 64 && r.videos.every(validEntry))) throw new Error("Saved playlists are invalid.");
  return rows;
}
function playlistsWrite(rows) {
  if (rows.length > 16) throw new Error("Remove a playlist before adding another (16 maximum).");
  const raw = JSON.stringify(rows);
  if (raw.length > 320000) throw new Error("Saved playlists exceed their storage limit.");
  localStorage.setItem(playlistsKey, raw);
}
function updatePlaylist(id, update) {
  const rows = playlistsRead();
  const at = rows.findIndex((x) => x.id === id);
  if (at < 0) throw new Error("This playlist no longer exists.");
  update(rows[at], rows, at);
  playlistsWrite(rows);
}
const playlistURL = (id) => "/playlists?list=" + encodeURIComponent(id);
function playlistName(value, rows, id) {
  const name = value.trim();
  if (!name || name.length > 60) throw new Error("Enter a playlist name of up to 60 characters.");
  if (rows.some((r) => r.id !== id && r.name.toLowerCase() === name.toLowerCase())) throw new Error("That playlist name is already used.");
  return name;
}
// Transfer files contain only independently verified public references, never titles or local IDs.
const playlistTransferLimit = 8192;
const playlistNewID = () => [...crypto.getRandomValues(new Uint8Array(12))].map((n) => n.toString(16).padStart(2, "0")).join("");
function transferEntries(data) {
  if (!data || data.version !== 1 || !Array.isArray(data.videos) || data.videos.length > 64 ||
      !data.videos.every((r) => r && channelRef(r.ch) && videoRef(r.id))) throw new Error("Invalid playlist transfer file.");
  const rows = [];
  for (const {ch, id} of data.videos) if (!rows.some((x) => sameVideo(x, {ch, id}))) rows.push({ch, id});
  return rows;
}
async function publicPlaylistEntries(entries) {
  const catalogs = new Map(), result = [], signal = AbortSignal.timeout(8000);
  for (const {ch, id} of transferEntries({version: 1, videos: entries})) {
    if (!catalogs.has(ch)) {
      const response = await fetch("/api/channel/" + encodeURIComponent(ch), {
        credentials, cache: "no-store", redirect: "error", signal
      });
      if (!response.ok && response.status !== 404) throw new Error("Could not verify public videos. Try again.");
      const catalog = response.ok ? await response.json() : null;
      catalogs.set(ch, catalog?.channel === ch && Array.isArray(catalog.videos) ? catalog.videos : []);
    }
    const video = catalogs.get(ch).find((entry) => entry?.id === id && !entry.unlisted && typeof entry.title === "string");
    if (video) result.push({ch, id, title: video.title.slice(0, 160)});
  }
  return result;
}
async function playlists() {
  document.title = "Playlists · RayTube";
  const id = new URLSearchParams(location.search).get("list"), rows = playlistsRead();
  const list = rows.find((x) => x.id === id);
  const status = el("p", { role: "status" });
  const input = el("input", { type: "text", maxlength: "60", value: list ? list.name : "", required: true, "aria-label": "Playlist name" });
  const save = el("form", { class: "source", onsubmit: (e) => {
    e.preventDefault();
    try {
      if (list) {
        updatePlaylist(id, (row, current) => { row.name = playlistName(input.value, current, id); });
        playlists().catch(fail);
      } else {
        const current = playlistsRead();
        const key = playlistNewID();
        playlistsWrite([...current, { id: key, name: playlistName(input.value, current), videos: [] }]);
        location.assign(playlistURL(key));
      }
    } catch (e) { status.textContent = e.message; }
  }}, input, " ", el("button", { type: "submit", text: list ? "Rename playlist" : "Create playlist" }));
  if (!list) {
    const file = el("input", { type: "file", accept: ".json,application/json", "aria-label": "Playlist transfer file", required: true });
    const name = el("input", { required: true, maxlength: "60", "aria-label": "Imported playlist name" });
    const importButton = el("button", { type: "submit", text: "Import public videos" });
    const importForm = el("form", { class: "source", onsubmit: async (event) => {
      event.preventDefault();
      if (importButton.disabled) return;
      importButton.disabled = true;
      try {
        const selected = file.files[0], requested = name.value;
        if (!selected || selected.size > playlistTransferLimit) throw new Error("Choose a playlist JSON file of at most 8 KiB.");
        const entries = transferEntries(JSON.parse(await selected.text()));
        const videos = await publicPlaylistEntries(entries);
        if (!videos.length) throw new Error("No known public videos to import.");
        const current = playlistsRead(), key = playlistNewID();
        playlistsWrite([...current, {id: key, name: playlistName(requested, current), videos}]);
        location.assign(playlistURL(key));
      } catch (error) { status.textContent = error.message; }
      finally { importButton.disabled = false; }
    }}, el("label", {}, "Imported playlist name ", name), " ", file, " ", importButton);
    render(el("h1", { text: "Playlists" }),
      el("p", { class: "source", text: id ? "That playlist is unavailable in this viewer." : "Saved only in this viewer, with no account or sync." }),
      el("p", { class: "source" }, el("a", { href: "/watch-later", text: "Watch later" })), save, importForm, status,
      el("ul", { class: "playlist-items" }, rows.map((r) => el("li", {}, el("a", { href: playlistURL(r.id), text: r.name })))));
    return;
  }
  const change = (ref, delta) => {
    try {
      updatePlaylist(id, (r) => {
        const at = r.videos.findIndex((x) => sameVideo(x, ref));
        if (at < 0) return;
        if (!delta) r.videos.splice(at, 1);
        else if (at + delta >= 0 && at + delta < r.videos.length) {
          [r.videos[at], r.videos[at + delta]] = [r.videos[at + delta], r.videos[at]];
        }
      });
      playlists().catch(fail);
    } catch (e) { status.textContent = e.message; }
  };
  const button = (text, label, disabled, onclick) => el("button", { text, "aria-label": label, disabled, onclick, type: "button" });
  const deletion = el("p", { class: "source" });
  const askDelete = button("Delete playlist", "Delete playlist", false, () => {
    const confirm = button("Delete local playlist", "Delete local playlist", false, () => {
      try { updatePlaylist(id, (_, current, at) => { current.splice(at, 1); }); location.assign("/playlists"); }
      catch (e) { status.textContent = e.message; }
    });
    const cancel = button("Cancel", "Cancel playlist deletion", false, () => { deletion.replaceChildren(askDelete); askDelete.focus(); });
    deletion.replaceChildren("Delete this local playlist? This won’t delete any videos. ", cancel, " ", confirm);
    cancel.focus();
  });
  deletion.append(askDelete);
  const exportButton = button("Export public videos", "Export public videos", false, async () => {
    exportButton.disabled = true;
    try {
      const entries = await publicPlaylistEntries(list.videos);
      if (!entries.length) throw new Error("No known public videos to export.");
      const data = JSON.stringify({version: 1, videos: entries.map(({ch, id}) => ({ch, id}))});
      const url = URL.createObjectURL(new Blob([data], {type: "application/json"}));
      const link = el("a", {href: url, download: "raytube-playlist.json"});
      document.body.append(link);
      link.click();
      link.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      status.textContent = `Exported ${entries.length} public videos; omitted names and unavailable or non-public entries.`;
    } catch (error) { status.textContent = error.message; }
    finally { exportButton.disabled = false; }
  });
  render(el("h1", { text: list.name }),
    el("p", { class: "source" }, el("a", { href: "/playlists", text: "All playlists" })), save, status,
    list.videos.length ? el("ol", { class: "playlist-items" }, list.videos.map((r, i) => el("li", {}, el("a", { href: watchLaterPath(r), text: r.title }), " ",
      button("Up", "Move up: " + r.title, !i, () => change(r, -1)), " ",
      button("Down", "Move down: " + r.title, i === list.videos.length - 1, () => change(r, 1)), " ",
      button("Remove", "Remove: " + r.title, false, () => change(r, 0))))) : el("p", { class: "source", text: "No videos saved here yet." }),
    exportButton, deletion);
}
function namedPlaylistControl(ch, id, title) {
  if (!channelRef(ch) || !videoRef(id)) return null;
  const ref = { ch, id, title: String(title).slice(0, 160) };
  const status = el("span", { role: "status" }), link = el("a", { href: "/playlists", text: "Playlists" });
  try {
    const rows = playlistsRead();
    if (!rows.length) return el("p", {}, link);
    const list = el("select", { "aria-label": "Add to playlist" }, rows.map((r) => el("option", { value: r.id, text: r.name })));
    return el("form", { class: "playlist-controls", onsubmit: (e) => {
      e.preventDefault();
      try {
        let added = false;
        updatePlaylist(list.value, (r) => {
          if (r.videos.some((v) => sameVideo(v, ref))) return;
          if (r.videos.length >= 64) throw new Error("This playlist already holds 64 videos.");
          r.videos.push(ref); added = true;
        });
        status.textContent = added ? "Saved to playlist." : "Already in this playlist.";
      } catch (err) { status.textContent = err.message; }
    }}, list, " ", el("button", { type: "submit", text: "Add to playlist" }), " ", link, " ", status);
  } catch (e) { return el("p", {}, link, " ", e.message); }
}

async function channel(ch) {
  const d = await api("/api/channel/" + encodeURIComponent(ch));
  document.title = d.profile.name + " · RayTube";
  render(el("div", { class: "profile" }, el("div", {}, el("h1", { text: d.profile.name }),
      el("div", { class: "muted", text: `@${d.profile.handle} · ${d.videos.length} videos` }))),
    followControl(d.channel, d.profile.name),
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

// TextTrack provides parsed, already-authorized cues; never mount cue markup as HTML.
function captionTranscript(video) {
  const search = el("input", {type: "search", maxlength: 120, "aria-label": "Search transcript"});
  const language = el("select", {"aria-label": "Transcript language"});
  const languageLabel = el("label", {hidden: true}, "Transcript language ", language);
  const result = el("ol", {class: "playlist-items"}), status = el("p", {role: "status"});
  const view = el("details", {}, el("summary", {text: "Caption transcript"}),
    languageLabel, el("label", {}, "Search transcript ", search), status, result);
  let element = null, hiddenByUs = null, tracks = [], preferred = "";
  function release() {
    if (hiddenByUs?.mode === "hidden") hiddenByUs.mode = "disabled";
    hiddenByUs = null;
  }
  function draw() {
    if (!view.open) return;
    result.replaceChildren();
    if (!element) { status.textContent = "No caption transcript is available."; return; }
    if (element.readyState === 3) { status.textContent = "Could not load captions."; return; }
    const cues = element.track.cues;
    if (!cues) { status.textContent = "Loading captions…"; return; }
    const query = search.value.trim().toLowerCase();
    let displayed = 0;
    for (let i = 0; i < Math.min(cues.length, 5000); i++) {
      const cue = cues[i], start = cue.startTime;
      if (!Number.isFinite(start) || start < 0) continue;
      const label = (cue.getCueAsHTML?.().textContent || cue.text || "").slice(0, 2000);
      if (!label.toLowerCase().includes(query)) continue;
      if (displayed++ >= 100) break;
      result.append(el("li", {}, el("button", {type: "button", text: dur(start), "aria-label": "Seek to " + dur(start),
        onclick: () => { video.currentTime = start; }}), " ", label));
    }
    status.textContent = displayed ? (displayed > 100 ? "First 100 matching captions." : displayed + " matching captions.") : "No matching captions.";
  }
  function activate() {
    if (element?.track.mode === "disabled") {
      hiddenByUs = element.track;
      hiddenByUs.mode = "hidden";
    }
    draw();
  }
  view.addEventListener("toggle", () => view.open ? activate() : (release(), result.replaceChildren()));
  search.addEventListener("input", draw);
  function choose() {
    release();
    element = tracks.find(t => t.srclang === language.value) || null;
    if (view.open) activate();
  }
  language.addEventListener("change", () => {
    preferred = language.value;
    choose();
  });
  return {view, set(nextTracks) {
    tracks = [...nextTracks];
    language.replaceChildren(...tracks.map(t => el("option", {value: t.srclang, text: t.label || t.srclang})));
    languageLabel.hidden = tracks.length < 2;
    if (tracks.some(t => t.srclang === preferred)) language.value = preferred;
    for (const track of tracks) {
      for (const event of ["load", "error"]) {
        track.addEventListener(event, () => { if (element === track) draw(); });
      }
    }
    choose();
  }};
}

function watchShare(ch, vid, video) {
  if (inSol) return null; // Never suggest copying the private Sol Watch origin.
  const url = new URL("/w/" + encodeURIComponent(ch) + "/" + encodeURIComponent(vid), location.origin);
  const field = el("input", {type: "url", readonly: true, "aria-label": "Watch link"});
  const atTime = el("input", {type: "checkbox", "aria-label": "Start at current time"});
  const status = el("p", {role: "status"});
  const button = el("button", {type: "button", text: "Copy link", onclick: async () => {
    update();
    try {
      await navigator.clipboard.writeText(field.value);
      status.textContent = "Link copied.";
    } catch (_) {
      field.focus();
      field.select();
      status.textContent = "Copy the selected link.";
    }
  }});
  function update() {
    url.search = "";
    const t = Math.floor(video.currentTime);
    if (atTime.checked && Number.isSafeInteger(t) && t > 0) url.searchParams.set("t", String(t));
    field.value = url.href;
  }
  const view = el("details", {}, el("summary", {text: "Share video"}),
    el("label", {}, "Start at current time ", atTime), el("label", {}, "Watch link ", field), button, status);
  view.addEventListener("toggle", update);
  atTime.addEventListener("change", update);
  return view;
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
  const speeds = [0.5, 0.75, 1, 1.25, 1.5, 1.75, 2];
  const transcript = captionTranscript(video);
  let preferredHeight = 0;
  const quality = el("select", {"aria-label": "Video quality", disabled: true, onchange: () => {
    const requested = Number(quality.value);
    if (!hls || !Number.isInteger(requested) || (requested && !hls.levels.some((level) => level.height === requested))) return;
    preferredHeight = requested;
    chooseQuality();
  }}, el("option", {value: 0, text: "Auto"}));
  function chooseQuality() {
    if (!hls) return;
    const level = preferredHeight ? hls.levels.findIndex((entry) => entry.height === preferredHeight) : -1;
    quality.value = level < 0 ? "0" : String(preferredHeight);
    hls.currentLevel = level;
  }
  const speedKey = "raytube:playback-speed:v1";
  let rate = 1;
  try {
    const saved = Number(localStorage.getItem(speedKey));
    if (speeds.includes(saved)) rate = saved;
  } catch (_) {} // Playback still works when browser storage is unavailable.
  const speed = el("select", {"aria-label": "Playback speed", onchange: () => {
    const selected = Number(speed.value);
    if (!speeds.includes(selected)) return;
    rate = selected;
    video.defaultPlaybackRate = video.playbackRate = rate;
    try { localStorage.setItem(speedKey, String(rate)); } catch (_) {}
  }}, speeds.map((n) => el("option", {value: n, selected: n === rate, text: n + "×"})));
  video.defaultPlaybackRate = video.playbackRate = rate;
  video.addEventListener("loadedmetadata", () => { video.playbackRate = rate; });
  const overlay = el("div", { class: "overlay" });
  const source = el("div", { class: "source" });
  render(el("div", { class: "watch solo" }, el("div", {},
    el("div", { class: "player" }, video, overlay),
    el("div", { class: "meta" }, el("h1", { text: d.title }),
      el("a", { class: "ch", href: "/c/" + d.channel, text: `${d.profile ? d.profile.name + " @" + d.profile.handle : d.channel}` }),
      el("span", { class: "muted", text: " · " + when(d.published) + (d.unlisted ? " · Unlisted" : "") }),
      watchLaterControl(ch, vid, d.title), namedPlaylistControl(ch, vid, d.title), watchShare(ch, vid, video),
      el("label", {}, "Playback speed ", speed), " ", el("label", {}, "Video quality ", quality), transcript.view),
    d.description ? el("div", { class: "desc", text: d.description }) : null, source)));
  if (!bases.length) { overlay.textContent = "No node can serve this video right now."; RT.state = "unavailable"; return; }

  const requestedTime = new URLSearchParams(location.search).get("t") || "";
  const initialTime = /^[0-9]{1,9}$/.test(requestedTime) ? Number(requestedTime) : 0;
  let i = -1, hls = null, resumeAt = initialTime, stallTimer = 0, manifest = d.here ? d.manifest : null;
  let resume = false;
  const next = async (why) => {
    clearTimeout(stallTimer);
    // Remember where the viewer was before detaching (detaching resets the clock).
    resumeAt = video.currentTime || resumeAt;
    resume = resume || (i >= 0 && (!video.paused || RT.state === "buffering"));
    if (hls) { hls.destroy(); hls = null; }
    quality.disabled = true;
    quality.replaceChildren(el("option", {value: 0, text: "Auto"}));
    if (++i >= bases.length) { overlay.textContent = "This video can't be played right now."; RT.state = "unavailable"; RT.error = why || ""; return; }
    if (i > 0) { RT.failovers++; overlay.textContent = "Switching source…"; }
    const base = bases[i];
    try {
      if (!manifest || base !== "") {
        const r = await fetch(mediaURL(base, ch, vid, "manifest.json"), { credentials });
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
    transcript.set(video.querySelectorAll("track"));
    if (manifest.thumbnail) video.poster = mediaURL(base, ch, vid, manifest.thumbnail);
    const onFatal = (why) => next(why);
    hls = attach(video, mediaURL(base, ch, vid, manifest.master), false, onFatal);
    if (hls) {
      const current = hls;
      current.on(Hls.Events.MANIFEST_PARSED, () => {
        if (hls !== current) return;
        const heights = [...new Set(current.levels.map((level) => level.height)
          .filter((height) => Number.isInteger(height) && height > 0 && height <= 8640))].sort((a, b) => a - b);
        quality.replaceChildren(el("option", {value: 0, text: "Auto"}),
          ...heights.map((height) => el("option", {value: height, text: height + "p"})));
        quality.disabled = heights.length < 2;
        if (!quality.disabled && preferredHeight) chooseQuality();
      });
    }
    if (hls === undefined) { // no MSE and no native HLS: the progressive MP4
      hls = null;
      video.src = mediaURL(base, ch, vid, manifest.mp4);
      video.onerror = () => onFatal("mp4 error");
    }
    if (resumeAt || resume) video.addEventListener("loadedmetadata", () => {
      if (resumeAt && Number.isFinite(video.duration) && resumeAt < video.duration) video.currentTime = resumeAt;
      else resumeAt = 0;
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
    const c = await (await fetch("/chat/challenge", { credentials })).json();
    const solution = await pow(c.challenge, c.bits);
    const r = await fetch("/chat/register", { method: "POST", credentials, headers: { "Content-Type": "application/json" },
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
      let r = await fetch(`/chat/${encodeURIComponent(ch)}/${encodeURIComponent(sid)}/messages`, { method: "POST", credentials,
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
  : parts[0] === "search" ? search() : parts[0] === "subscriptions" ? subscriptions()
  : parts[0] === "watch-later" ? watchLater() : parts[0] === "playlists" ? playlists() : home();
route.catch(fail);
if (!RT.page) fetch("/api/home", { credentials }).then((r) => r.json()).then((d) => (document.getElementById("node").textContent = d.node ? "Node " + d.node + " · " : "")).catch(() => {});
})();
