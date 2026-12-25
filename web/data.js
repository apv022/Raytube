// Channels and videos, from this node or, when it doesn't know them, straight from the node the
// viewer followed them at. A page address never names another node: only the viewer's own library
// does, so a link can't make a browser contact an address its owner never chose.
import {api, HTTPError, cleanBase, mediaURL, channelID} from "./lib.js";
import * as lib from "./library.js";
import {remoteCatalog} from "./verify.js";
import {sha256} from "./hash.js";

export let node = null;
export async function getNode() { return (node ||= await api("/api/node")); }

export const listing = (c, e, base) => ({channel: c.channel, handle: c.profile.handle, channel_name: c.profile.name, avatar: !!c.profile.avatar, id: e.id, title: e.title, duration: e.duration, published: e.published,
  kind: e.kind, captions: e.captions, height: e.height, sensitive: e.sensitive, thumb: e.thumbnail, here: false, endpoint: base, base});

export function baseOf(ch, vid) {
  const f = lib.get("follows", ch)?.base;
  if (f || !vid) return cleanBase(f);
  const k = lib.refKey(ch, vid);
  for (const kind of ["later", "likes", "history"]) { const b = lib.get(kind, k)?.base; if (b) return cleanBase(b); }
  for (const l of lib.entries("lists")) for (const v of l.videos) if (v.ch === ch && v.id === vid && v.base) return cleanBase(v.base);
  return "";
}
async function orRemote(path, ch, vid, shape) {
  try { return await api(path); } catch (e) {
    const base = e instanceof HTTPError && e.status === 404 && channelID(ch) ? baseOf(ch, vid) : "";
    if (!base) throw e;
    const {catalog: c, checked} = await remoteCatalog(base, ch);
    const out = shape(c, base);
    if (!out) throw e;
    return {...out, remote: base, checked};
  }
}
export function channelFrom(c, base) {
  const vs = c.videos.map((e) => listing(c, e, base));
  return {channel: c.channel, profile: c.profile, endpoints: [base, ...c.endpoints.filter((x) => cleanBase(x) !== base)], closed: c.closed, videos: vs, total: vs.length, more: false,
    info: {}, live: (c.live || []).map((l) => ({...l, channel: c.channel, channel_name: c.profile.name, handle: c.profile.handle, avatar: !!c.profile.avatar, endpoint: base})),
    playlists: (c.playlists || []).map((p) => { const f = c.videos.find((v) => v.id === p.videos[0]); return {id: p.id, title: p.title, description: p.description, channel: c.channel, channel_name: c.profile.name, count: p.videos.length, first: f?.id, thumb: f?.thumbnail, endpoint: base}; })};
}
export const getChannel = (ch, q = "") => orRemote(`/api/channel/${encodeURIComponent(ch)}${q}`, ch, "", channelFrom);
export const getPlaylist = (ch, pid) => orRemote(`/api/playlist/${ch}/${pid}`, ch, "", (c, base) => {
  const p = c.playlists?.find((x) => x.id === pid);
  return p && {playlist: {...p, count: p.videos.length, channel: ch, channel_name: c.profile.name}, profile: c.profile, videos: p.videos.map((id) => c.videos.find((v) => v.id === id)).filter(Boolean).map((e) => listing(c, e, base))};
});
export const getVideo = (ch, vid) => orRemote(`/api/video/${ch}/${vid}`, ch, vid, (c, base) => {
  const e = c.videos.find((v) => v.id === vid);
  return e && {...e, channel: ch, id: vid, here: false, own: false, profile: c.profile, endpoints: [base, ...c.endpoints.filter((x) => cleanBase(x) !== base)], tags: e.tags || [], chapters: e.chapters || [],
    manifest_sha256: e.manifest.sha256, related: c.videos.filter((v) => v.id !== vid).slice(0, 20).map((v) => listing(c, v, base))};
});

// sources lists where a video can play from, best first. "" is this node.
export function sources(d) {
  const own = cleanBase(node?.node?.url);
  const others = [...new Set((d.endpoints || []).map(cleanBase).filter((b) => b && b !== own && b !== location.origin && !(location.protocol === "https:" && b.startsWith("http:"))))];
  return d.here ? (d.busy && others.length ? [...others, ""] : ["", ...others]) : others;
}
// getManifest returns the video's file list, checked against the digest in the signed catalog.
export async function getManifest(d, bases) {
  if (d.manifest) return d.manifest;
  let last = new Error("Nobody is serving this video right now.");
  for (const b of bases) {
    try {
      const r = await fetch(mediaURL(b, d.channel, d.id, "manifest.json"), {credentials: "omit", signal: AbortSignal.timeout(20000)});
      if (!r.ok) throw new Error("That copy is gone.");
      const text = await r.text();
      if ((await sha256(text)) !== d.manifest_sha256) throw new Error("A changed file was refused.");
      return JSON.parse(text);
    } catch (e) { last = e; }
  }
  throw last;
}

// parseLink understands a pasted RayTube link or channel ID.
export function parseLink(s) {
  s = s.trim();
  if (channelID(s)) return {kind: "c", ch: s, base: ""};
  let u;
  try { u = new URL(s); } catch { return null; }
  const p = u.pathname.split("/").filter(Boolean), base = cleanBase(u.origin);
  if (base && !p.length && base !== location.origin) return {kind: "n", base};
  if (!base || !["c", "w", "p", "l"].includes(p[0]) || !channelID(p[1])) return null;
  return {kind: p[0], ch: p[1], id: p[2] || "", base: base === location.origin || base === cleanBase(node?.node?.url) ? "" : base, path: u.pathname + u.search};
}
