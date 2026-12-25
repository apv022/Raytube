// The viewer's own library: channels followed, watch later, liked, playlists, history, hidden
// channels and preferences. It lives in this browser. Inside Sol the same data is also kept on the
// owner's node, so all their devices share it; the public node never sees it.
//
// Every entry carries the time it changed, and a removed one stays as a marker for a while, so two
// devices that changed different things can be merged without losing either.
import {inSol, channelID, videoID, cleanBase} from "./lib.js";

const KEY = "raytube:library:v2";
const KEEP_GONE = 90 * 864e5, MAX_HISTORY = 1000;
const kinds = ["follows", "later", "likes", "lists", "history", "hidden"];
const DEFAULTS = {autoplay: true, startPlaying: true, history: true, sensitive: "blur", quality: 0, captions: "", rate: 1, volume: 1, muted: false, captionSize: "m", theater: false, loop: false};

const empty = () => ({v: 2, follows: {}, later: {}, likes: {}, lists: {}, history: {}, hidden: {}, prefs: {}});
let lib = null;
const listeners = new Set();
export const onChange = (f) => { listeners.add(f); return () => listeners.delete(f); };

const clip = (s, n) => (typeof s === "string" ? s.slice(0, n) : "");
export const refKey = (ch, id) => ch + "/" + id;

function cleanRef(x) {
  if (!x || !channelID(x.ch) || !videoID(x.id)) return null;
  const r = {ch: x.ch, id: x.id, title: clip(x.title, 160), name: clip(x.name, 80), dur: Number(x.dur) || 0};
  if (x.av) r.av = true;
  const b = cleanBase(x.base);
  if (b) r.base = b;
  return r;
}
// clean rebuilds a library from anything: storage, a file, another device. What doesn't fit is
// left out.
export function clean(d) {
  const out = empty();
  if (!d || typeof d !== "object") return out;
  const each = (kind, f, max) => {
    let n = 0;
    for (const [k, x] of Object.entries(d[kind] || {})) {
      const at = Number(x?.at);
      if (!Number.isFinite(at) || at <= 0 || at > Date.now() + 864e5 || n >= max) continue;
      if (x.gone) { if (Date.now() - at < KEEP_GONE && k.length < 120) out[kind][k] = {at, gone: true}; continue; }
      const y = f(x, k);
      if (y) { out[kind][k] = {...y, at}; n++; }
    }
  };
  const ref = (x, k) => { const r = cleanRef(x); return r && refKey(r.ch, r.id) === k ? r : null; };
  each("follows", (x, k) => channelID(k) && {name: clip(x.name, 80), handle: clip(x.handle, 32), base: cleanBase(x.base), avatar: !!x.avatar}, 2000);
  each("hidden", (x, k) => channelID(k) && {name: clip(x.name, 80)}, 2000);
  each("later", (x, k) => { const r = ref(x, k); return r && {...r, pos: Number(x.pos) || 0}; }, 2000);
  each("likes", ref, 5000);
  each("history", (x, k) => { const r = ref(x, k); return r && {...r, t: Math.max(0, Number(x.t) || 0)}; }, MAX_HISTORY);
  each("lists", (x, k) => /^[a-z0-9]{8,24}$/.test(k) && clip(x.name, 60).trim() && {name: clip(x.name, 60).trim(), videos: (Array.isArray(x.videos) ? x.videos : []).map(cleanRef).filter(Boolean).slice(0, 1000)}, 500);
  for (const k of Object.keys(DEFAULTS)) if (typeof d.prefs?.[k] === typeof DEFAULTS[k]) out.prefs[k] = d.prefs[k];
  out.prefsAt = Number(d.prefsAt) || 0;
  return out;
}
export function merge(a, b) {
  const out = empty();
  for (const kind of kinds) for (const src of [a, b]) for (const [k, x] of Object.entries(src[kind])) if (!(out[kind][k]?.at >= x.at)) out[kind][k] = x;
  const newer = (b.prefsAt || 0) > (a.prefsAt || 0) ? b : a;
  out.prefs = {...newer.prefs};
  out.prefsAt = newer.prefsAt || 0;
  const h = Object.entries(out.history).filter(([, x]) => !x.gone);
  if (h.length > MAX_HISTORY) for (const [k] of h.sort((x, y) => x[1].at - y[1].at).slice(0, h.length - MAX_HISTORY)) delete out.history[k];
  return out;
}

// Libraries from RayTube 0.1 kept three separate lists. They are read once; the old keys stay.
function legacy() {
  const out = empty(), now = Date.now();
  const read = (k) => { try { return JSON.parse(localStorage.getItem(k)) || []; } catch { return []; } };
  const rows = (x) => (Array.isArray(x) ? x : []);
  rows(read("raytube:subscriptions:v1")).forEach((x, i) => { if (channelID(x?.id)) out.follows[x.id] = {name: x.name, at: now - i}; });
  rows(read("raytube:watch-later:v1")).forEach((x, i) => { const r = cleanRef(x); if (r) out.later[refKey(r.ch, r.id)] = {...r, pos: i, at: now - i}; });
  rows(read("raytube:playlists:v1")).forEach((x, i) => { if (typeof x?.id === "string") out.lists[x.id] = {name: x.name, videos: x.videos, at: now - i}; });
  const rate = Number(localStorage.getItem("raytube:playback-speed:v1"));
  if (rate >= 0.25 && rate <= 4) { out.prefs.rate = rate; out.prefsAt = now; }
  return clean(out);
}

let memoryOnly = false;
function load() {
  if (lib) return lib;
  let raw = null;
  try { raw = localStorage.getItem(KEY); if (raw === null) { lib = legacy(); write(); return lib; } } catch { memoryOnly = true; }
  try { lib = clean(JSON.parse(raw)); } catch { lib = empty(); }
  return lib;
}
function write() {
  try { localStorage.setItem(KEY, JSON.stringify(lib)); memoryOnly = false; } catch { memoryOnly = true; }
}
export const notSaved = () => (load(), memoryOnly);
function changed(kind) {
  write();
  for (const f of listeners) f(kind);
  pushSoon();
}
window.addEventListener("storage", (e) => { // another tab of this browser
  if (e.key !== KEY || !e.newValue) return;
  try { lib = merge(load(), clean(JSON.parse(e.newValue))); } catch { return; }
  for (const f of listeners) f("other");
});

export const get = (kind, k) => { const x = load()[kind][k]; return x && !x.gone ? x : null; };
export function put(kind, k, x) { load()[kind][k] = {...x, at: Date.now()}; lib = clean(lib); changed(kind); }
export function remove(kind, k) { if (load()[kind][k]) { lib[kind][k] = {at: Date.now(), gone: true}; changed(kind); } }
export const entries = (kind) => Object.entries(load()[kind]).filter(([, x]) => !x.gone).map(([k, x]) => ({key: k, ...x}));
export const newest = (kind) => entries(kind).sort((a, b) => b.at - a.at);
export function clear(kind) { for (const {key} of entries(kind)) lib[kind][key] = {at: Date.now(), gone: true}; changed(kind); }

export const pref = (k) => load().prefs[k] ?? DEFAULTS[k];
export function setPref(k, v) { load().prefs[k] = v; lib.prefsAt = Date.now(); changed("prefs"); }

export const follows = () => newest("follows").sort((a, b) => a.name.localeCompare(b.name));
export const laterList = () => entries("later").sort((a, b) => a.pos - b.pos || b.at - a.at);
export function toggleLater(ref) {
  const k = refKey(ref.ch, ref.id);
  if (get("later", k)) { remove("later", k); return false; }
  const first = laterList()[0];
  put("later", k, {...cleanRef(ref), pos: first ? first.pos - 1 : 0});
  return true;
}
export function orderLater(keys) { keys.forEach((k, i) => { const x = lib.later[k]; if (x && !x.gone && x.pos !== i) lib.later[k] = {...x, pos: i, at: Date.now()}; }); changed("later"); }
export function toggleLike(ref) {
  const k = refKey(ref.ch, ref.id);
  if (get("likes", k)) { remove("likes", k); return false; }
  put("likes", k, cleanRef(ref));
  return true;
}
export function progress(ref, t) {
  if (!pref("history")) return;
  const k = refKey(ref.ch, ref.id);
  load().history[k] = {...cleanRef(ref), t: Math.floor(t), at: Date.now()};
  changed("history");
}
export const resumeAt = (ch, id, d) => { const h = get("history", refKey(ch, id)); return h && h.t > 5 && (!d || h.t < d * 0.95) ? h.t : 0; };

const newID = () => [...crypto.getRandomValues(new Uint8Array(12))].map((n) => n.toString(16).padStart(2, "0")).join("");
export function makeList(name, videos = []) {
  name = name.trim();
  if (!name || name.length > 60) throw new Error("Give the playlist a name of up to 60 characters.");
  if (entries("lists").some((l) => l.name.toLowerCase() === name.toLowerCase())) throw new Error("You already have a playlist with that name.");
  const id = newID();
  put("lists", id, {name, videos});
  return id;
}
export function renameList(id, name) {
  const l = get("lists", id);
  if (!l) throw new Error("That playlist is gone.");
  name = name.trim();
  if (!name || name.length > 60) throw new Error("Give the playlist a name of up to 60 characters.");
  put("lists", id, {...l, name});
}
export const setList = (id, videos) => { const l = get("lists", id); if (l) put("lists", id, {...l, videos}); };
export function inList(id, ref) { return !!get("lists", id)?.videos.some((v) => v.ch === ref.ch && v.id === ref.id); }
export function toggleInList(id, ref) {
  const l = get("lists", id);
  if (!l) return false;
  const had = inList(id, ref);
  setList(id, had ? l.videos.filter((v) => !(v.ch === ref.ch && v.id === ref.id)) : [...l.videos, cleanRef(ref)]);
  return !had;
}

// A playlist as a file holds only public IDs: no names, titles or addresses.
export const exportList = (id) => JSON.stringify({version: 1, videos: (get("lists", id)?.videos || []).map(({ch, id}) => ({ch, id}))}, null, 1);
export function readList(text) {
  const d = JSON.parse(text), seen = new Set();
  if (d?.version !== 1 || !Array.isArray(d.videos)) throw new Error("That isn't a RayTube playlist file.");
  const vs = d.videos.filter((v) => channelID(v?.ch) && videoID(v?.id) && !seen.has(v.ch + v.id) && seen.add(v.ch + v.id)).slice(0, 1000);
  if (!vs.length) throw new Error("That playlist file has no videos.");
  return vs.map(({ch, id}) => ({ch, id}));
}
export const exportAll = () => JSON.stringify({type: "raytube.library", ...load()}, null, 1);
export function importAll(text) {
  const d = JSON.parse(text);
  if (d?.type !== "raytube.library" || d.v !== 2) throw new Error("That isn't a RayTube library file.");
  lib = merge(load(), clean(d));
  changed("all");
}

// --- the same library on the owner's node, inside Sol ---
let rev = -1, timer = 0, busy = false, again = false;
export let syncState = inSol ? "waiting" : "browser";
async function sync() {
  if (busy) { again = true; return; }
  busy = true;
  try {
    for (let i = 0; i < 4; i++) {
      if (rev < 0) {
        const r = await fetch("/api/library", {credentials: "same-origin", cache: "no-store"});
        if (!r.ok) throw new Error();
        take(await r.json());
      }
      const body = JSON.stringify({rev, data: load()});
      const r = await fetch("/api/library", {method: "PUT", credentials: "same-origin", headers: {"Content-Type": "application/json"}, body});
      if (r.status === 409) { take(await r.json()); continue; }
      if (!r.ok) throw new Error();
      rev = (await r.json()).rev;
      syncState = "synced";
      break;
    }
  } catch { syncState = "offline"; }
  busy = false;
  if (again) { again = false; pushSoon(); }
}
function take(j) {
  rev = j.rev;
  if (!j.data) return;
  const before = JSON.stringify(load());
  lib = merge(lib, clean(j.data));
  if (JSON.stringify(lib) !== before) { write(); for (const f of listeners) f("other"); }
}
function pushSoon() {
  if (!inSol) return;
  clearTimeout(timer);
  timer = setTimeout(sync, 1500);
}
if (inSol) {
  load();
  sync();
  document.addEventListener("visibilitychange", () => { if (document.visibilityState === "visible") { rev = -1; sync(); } else if (timer) { clearTimeout(timer); sync(); } });
}
load();
