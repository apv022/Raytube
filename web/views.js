// The pages: home, explore, following, library, channel, playlist and about.
import {el, add, icon, api, button, iconButton, dur, ago, plural, bytes, count, LABELS, LICENCES, langName, linked, say, fail, copy, inSol, cleanBase, channelID, videoID, watchPath, saveFile, dialog, when} from "./lib.js";
import * as lib from "./library.js";
import {grid, videoCard, videoRow, liveCard, channelTile, playlistCard, followButton, avatar, thumb, empty, fromRef, refOf, shareURL, hiddenByViewer} from "./cards.js";
import {getNode, getChannel, getPlaylist, getVideo, parseLink, channelFrom, node, listing} from "./data.js";
import {remoteCatalog} from "./verify.js";
import {shareDialog, reportDialog} from "./share.js";
import {choose} from "../ui/js/choice.js";
import {confirm} from "../ui/js/dialog.js";
import * as prefs from "./look.js";

export const homePath = inSol ? "/watch" : "/";
const shelf = (title, body, more) => el("section", {class: "ui-shelf"}, el("div", {class: "ui-shelf-head"}, el("h2", {text: title}), more ? el("a", {href: more, text: "See all"}) : null), body);
const scroller = (items) => el("div", {class: "ui-scroller", role: "group"}, items);
const heading = (title, ...end) => el("div", {class: "page-head"}, el("h1", {text: title}), end.length ? el("div", {class: "ui-actions"}, end) : null);

// pages adds a "Show more" button that fetches the next page of a list.
function pages(box, d, url, opts) {
  let off = d.videos.length;
  const g = grid(d.videos, opts);
  const b = button("Show more", async () => {
    b.disabled = true;
    try {
      const n = await api(url + (url.includes("?") ? "&" : "?") + "offset=" + off);
      off += n.videos.length;
      g.append(...grid(n.videos, opts).children);
      if (!n.more) b.remove();
    } catch (e) { fail(e); }
    b.disabled = false;
  }, {variant: "outline"});
  add(box, [g, d.more ? el("div", {class: "more"}, b) : null]);
  return box;
}
export function chips(list, value, onpick, label) {
  const row = el("div", {class: "ui-chips", "data-bleed": true, role: "group", "aria-label": label});
  const draw = (v) => row.replaceChildren(...list.map((c) => el("button", {class: "ui-chip", type: "button", "aria-pressed": String(c.value === v), onclick: () => { draw(c.value); onpick(c.value); }, text: c.label})));
  draw(value);
  return row;
}

export async function home() {
  const [d] = await Promise.all([api("/api/home"), getNode()]);
  const cats = Object.entries(d.categories).sort((a, b) => b[1] - a[1]).map(([c]) => ({value: c, label: LABELS[c] || c}));
  const latest = el("div");
  const page = el("div", {class: "ui-stack", "data-gap": "lg"}, el("h1", {class: "ui-visually-hidden", text: d.node}));
  if (!d.videos.length && !d.live.length) {
    page.append(empty("video", "Nothing here yet", inSol ? "Publish your first video in Studio, or follow a channel from another node." : "This node hasn't published anything yet. You can still follow channels from other nodes.",
      inSol ? el("a", {class: "ui-button", "data-variant": "primary", href: "/studio", text: "Open Studio"}) : null, el("a", {class: "ui-button", href: "/search", text: "Add a channel by link"})));
    return {title: d.node, node: page};
  }
  const show = async (c) => {
    page.toggleAttribute("data-filtered", !!c);
    const fresh = el("div");
    try { const url = "/api/search?category=" + encodeURIComponent(c); c ? pages(fresh, await api(url), url) : pages(fresh, d, "/api/home"); latest.replaceChildren(fresh); } catch (e) { fail(e); }
  };
  if (cats.length > 1) page.append(chips([{value: "", label: "All"}, ...cats], "", show, "Categories"));
  const go = lib.newest("history").filter((h) => h.t > 5 && (!h.dur || h.t < h.dur * 0.95)).slice(0, 12);
  const extra = [];
  if (d.live.length) extra.push(shelf("Live and upcoming", scroller(d.live.map(liveCard))));
  if (go.length) extra.push(shelf("Continue watching", scroller(go.map((h) => videoCard(fromRef(h)))), "/library/history"));
  extra.forEach((e) => { e.classList.add("unfiltered"); page.append(e); });
  page.append(el("section", {class: "ui-shelf"}, el("div", {class: "ui-shelf-head"}, el("h2", {text: "Latest"})), latest));
  if (d.channels.length > 1) { const s = shelf("Channels", scroller(d.channels.map((c) => channelTile(c)))); s.classList.add("unfiltered"); page.append(s); }
  await show("");
  return {title: d.node, node: page};
}

// openRemote shows a channel that lives on another node, for the viewer to follow.
export async function openRemote(l) {
  if (l.kind === "n") return openNode(l.base);
  const body = el("div", {class: "ui-stack"}, el("p", {class: "ui-muted", text: "Asking " + l.base + "…"}), el("progress", {class: "ui-progress"}));
  const d = dialog("Channel on another node", body);
  try {
    const {catalog: c, checked} = await remoteCatalog(l.base, l.ch, true);
    const x = channelFrom(c, l.base);
    body.replaceChildren(el("div", {class: "ui-cluster"}, avatar(c.channel, c.profile.name, c.profile.avatar, l.base, "lg"), el("div", {}, el("strong", {text: c.profile.name}), el("p", {class: "ui-muted", text: `@${c.profile.handle} · ${plural(x.total, "video")}`}))),
      c.profile.description ? el("p", {class: "clamp", text: c.profile.description}) : null,
      el("p", {class: "ui-hint", text: (checked ? "The channel's signature is good. " : "This browser can't check the channel's signature itself. ") + `Following keeps ${l.base} in your library, and its videos play from there and from its mirrors.`}),
      el("div", {class: "ui-actions"}, followButton({id: c.channel, name: c.profile.name, handle: c.profile.handle, base: l.base, avatar: !!c.profile.avatar}, {onchange: () => {}}),
        button("Open", () => { d.close(); if (lib.get("follows", l.ch)) go(l.kind === "w" ? watchPath(l.ch, l.id) : "/c/" + l.ch); else location.assign(l.base + l.path); }, {variant: "outline"})));
  } catch (e) {
    body.replaceChildren(el("p", {text: location.protocol === "https:" && l.base.startsWith("http:") ? "This page is on HTTPS, so your browser won't ask a plain HTTP address." : e.message + " It may be offline" + (l.base.endsWith(".onion") ? ", and .onion addresses only open in Tor Browser." : ".")}),
      el("div", {class: "ui-actions"}, el("a", {class: "ui-button", href: l.base + l.path, rel: "noopener noreferrer", text: "Open it on its own node"})));
  }
}
async function openNode(base) {
  const body = el("div", {class: "ui-stack"}, el("p", {class: "ui-muted", text: "Asking " + base + "…"}));
  dialog("Another node", body);
  try {
    const r = await fetch(base + "/node.json", {credentials: "omit", signal: AbortSignal.timeout(20000)}), n = r.ok && await r.json();
    if (!n || n.type !== "raytube.node") throw new Error();
    const chans = (Array.isArray(n.channels) ? n.channels : []).filter((c) => channelID(c.channel)).slice(0, 50);
    body.replaceChildren(el("p", {}, el("strong", {text: String(n.name || base)}), n.about ? " · " + String(n.about).slice(0, 300) : ""), el("ul", {class: "ui-media-list"}, chans.map((c) => el("li", {class: "ui-media-row"}, avatar(c.channel, String(c.name), !!c.avatar, base, "sm"), el("span", {class: "ui-media-text"}, el("span", {class: "ui-media-title", text: String(c.name)}), el("span", {class: "ui-media-sub", text: "@" + c.handle})), followButton({id: c.channel, name: String(c.name), handle: String(c.handle), base, avatar: !!c.avatar})))), chans.length ? null : el("p", {text: "It has no channels yet."}));
  } catch { body.replaceChildren(el("p", {text: "No RayTube node answered there."}), el("a", {class: "ui-button", href: base, rel: "noopener noreferrer", text: "Open the address"})); }
}
let go = (p) => location.assign(p);
export const setGo = (f) => { go = f; };

const SORTS = [["", "Best match"], ["new", "Newest"], ["old", "Oldest"], ["long", "Longest"], ["plays", "Most played here"]];
const FILTERS = [
  {k: "date", label: "Upload date", options: [["", "Any time"], ["today", "Today"], ["week", "This week"], ["month", "This month"], ["year", "This year"]]},
  {k: "length", label: "Length", options: [["", "Any length"], ["short", "Under 4 minutes"], ["medium", "4 to 20 minutes"], ["long", "Over 20 minutes"]]},
  {k: "category", label: "Category", options: [["", "Any category"], ...Object.entries(LABELS)]},
  {k: "language", label: "Language", options: [["", "Any language"]]},
  {k: "licence", label: "Licence", options: [["", "Any licence"], ...Object.entries(LICENCES)]},
];
export async function explore(_, q) {
  const text = q.get("q") || "", l = parseLink(text);
  await getNode();
  if (l) {
    if (l.base) { openRemote(l); q.delete("q"); } else return {redirect: l.kind === "c" ? "/c/" + l.ch : l.path || "/c/" + l.ch};
  }
  const url = "/api/search?" + q, d = await api(url);
  const active = [...q.keys()].some((k) => k !== "q" && k !== "sort");
  const set = (k, v) => { const n = new URLSearchParams(q); v ? n.set(k, v) : n.delete(k); go("/search" + (String(n) ? "?" + n : "")); };
  const label = (list, v) => (list.find(([x]) => x === v) || list[0])[1];
  const langs = Object.keys(d.languages || {}).sort();
  const bar = el("div", {class: "ui-chips filters", "data-bleed": true, role: "group", "aria-label": "Filters"},
    el("button", {class: "ui-chip", type: "button", "aria-pressed": String(!!q.get("sort")), onclick: async (e) => { const v = await choose(e.currentTarget, {title: "Order", value: q.get("sort") || "", options: SORTS.map(([value, label]) => ({value, label}))}); if (v !== null) set("sort", v); }}, label(SORTS, q.get("sort") || ""), icon("chevron-down")),
    FILTERS.map((f) => {
      const options = f.k === "language" ? [f.options[0], ...langs.map((c) => [c, langName(c)])] : f.options, v = q.get(f.k) || "";
      if (f.k === "language" && !langs.length && !v) return null;
      return el("button", {class: "ui-chip", type: "button", "aria-pressed": String(!!v), onclick: async (e) => { const x = await choose(e.currentTarget, {title: f.label, value: v, options: options.map(([value, label]) => ({value, label}))}); if (x !== null) set(f.k, x); }}, v ? label(options, v) : f.label, icon("chevron-down"));
    }),
    [["captions", "Captions"], ["hd", "HD"], ["replay", "Stream replays"]].map(([k, t]) => el("button", {class: "ui-chip", type: "button", "aria-pressed": String(!!q.get(k)), onclick: () => set(k, q.get(k) ? "" : "1"), text: t})),
    q.get("tag") ? el("button", {class: "ui-chip", type: "button", "aria-pressed": "true", onclick: () => set("tag", "")}, "#" + q.get("tag"), icon("close")) : null,
    active ? el("button", {class: "ui-chip", type: "button", onclick: () => go("/search" + (text ? "?q=" + encodeURIComponent(text) : "")), text: "Clear filters"}) : null);
  const page = el("div", {class: "ui-stack", "data-gap": "lg"}, heading(text && !l ? `Results for “${text}”` : "Explore"), bar);
  if (d.live?.length) page.append(shelf("Live", scroller(d.live.map(liveCard))));
  if (d.channels?.length) page.append(shelf("Channels", scroller(d.channels.map((c) => channelTile(c)))));
  if (d.playlists?.length) page.append(shelf("Playlists", scroller(d.playlists.map(playlistCard))));
  const box = el("div");
  if (d.videos.length) page.append(el("section", {class: "ui-shelf"}, el("div", {class: "ui-shelf-head"}, el("h2", {text: text || active ? plural(d.total, "video") : "All videos"})), pages(box, d, url)));
  else if (!d.channels?.length && !d.playlists?.length && !d.live?.length)
    page.append(empty("search", "Nothing found", active ? "Try fewer filters." : "This node searches its own channels and the ones it follows. Try other words, or paste a link to a channel on another node."));
  page.append(addByLink());
  return {title: text ? text + " · Search" : "Explore", node: page};
}
function addByLink() {
  const input = el("input", {class: "ui-input", type: "url", inputmode: "url", placeholder: "http://…/c/rt1…", "aria-label": "Link to a channel or video", id: "add-link", autocomplete: "off"});
  return el("section", {class: "ui-card addlink"}, el("div", {}, el("h2", {text: "Follow a channel on another node"}), el("p", {class: "ui-muted", text: "Paste any RayTube link, or a node's address. There is no central directory: nodes find each other through links and through the nodes they already follow."})),
    el("form", {class: "ui-input-group", onsubmit: async (e) => {
      e.preventDefault();
      await getNode();
      const l = parseLink(input.value);
      if (!l) return say("That isn't an address. A RayTube link looks like http://…/c/rt1… or …/w/rt1…/…", {tone: "danger"});
      l.base ? openRemote(l) : go(l.path || "/c/" + l.ch);
    }}, input, el("button", {class: "ui-button", type: "submit", text: "Look it up"})));
}

export async function following() {
  const f = lib.follows();
  if (!f.length) return {title: "Following", node: el("div", {class: "ui-stack", "data-gap": "lg"}, heading("Following"), empty("heart", "You don't follow anyone yet", "Follow a channel and its new videos show up here, whichever node it lives on. The list stays in " + (inSol ? "your Sol." : "this browser: no account, and nobody is told."), el("a", {class: "ui-button", "data-variant": "primary", href: "/search", text: "Find channels"})), addByLink())};
  const d = await api("/api/feed?c=" + f.map((x) => x.key).slice(0, 200).join(","));
  const known = new Set(d.known);
  const strip = scroller(f.map((c) => channelTile({id: c.key, name: c.name, handle: c.handle, avatar: c.avatar}, known.has(c.key) ? "" : c.base)));
  const live = el("div"), feed = el("div"), notes = el("div", {class: "ui-stack", "data-gap": "xs"});
  const drawLive = (ls) => live.replaceChildren(...(ls.length ? [shelf("Live and upcoming", scroller(ls.map(liveCard)))] : []));
  drawLive(d.live);
  pages(feed, d, "/api/feed?c=" + f.map((x) => x.key).slice(0, 200).join(","));
  const rest = f.filter((x) => !known.has(x.key));
  const page = el("div", {class: "ui-stack", "data-gap": "lg"}, heading("Following", button("Manage", () => manageFollows(), {variant: "outline", ico: "edit"})), strip, live, el("section", {class: "ui-shelf"}, el("div", {class: "ui-shelf-head"}, el("h2", {text: "New videos"})), feed), notes);
  if (rest.length) {
    const got = [], lives = [...d.live];
    notes.append(el("p", {class: "ui-muted", role: "status", text: `Asking ${plural(rest.length, "other node")}…`}));
    Promise.all(rest.map(async (x) => {
      if (!cleanBase(x.base)) return x.name;
      try { const c = channelFrom((await remoteCatalog(cleanBase(x.base), x.key)).catalog, cleanBase(x.base)); got.push(...c.videos.slice(0, 30)); lives.push(...c.live); return ""; } catch { return x.name; }
    })).then((bad) => {
      bad = bad.filter(Boolean);
      notes.replaceChildren(...(bad.length ? [el("p", {class: "ui-muted", text: `Couldn't reach ${bad.join(", ")} just now. ${bad.length === 1 ? "Its" : "Their"} videos come back when the node does.`})] : []));
      if (!got.length) return;
      const all = [...d.videos, ...got].sort((a, b) => new Date(b.published) - new Date(a.published));
      feed.replaceChildren();
      pages(feed, {videos: all, more: d.more}, "/api/feed?c=" + d.known.join(","));
      drawLive(lives);
    });
  }
  return {title: "Following", node: page};
}
function manageFollows() {
  const list = el("ul", {class: "ui-media-list"});
  const draw = () => list.replaceChildren(...lib.follows().map((c) => el("li", {class: "ui-media-row"}, avatar(c.key, c.name, false, "", "sm"), el("span", {class: "ui-media-text"}, el("span", {class: "ui-media-title", text: c.name}), el("span", {class: "ui-media-sub", text: "@" + (c.handle || "") + (c.base ? " · " + c.base.replace(/^https?:\/\//, "") : "")})),
    button("Unfollow", () => { lib.remove("follows", c.key); draw(); }, {size: "sm", variant: "outline"}))));
  draw();
  dialog("Channels you follow", list, {onclose: () => go(location.pathname)});
}

// --- library ---
const saved = () => (inSol ? { waiting: "Saving to your Sol…", synced: "Kept on your node and shared with your devices.", offline: "Saved in this browser. Your node will get it when it answers." }[lib.syncState] : lib.notSaved() ? "This browser isn't letting RayTube save anything, so this is gone when you close the page." : "Kept in this browser only. This node can't see it.");

export async function library() {
  const h = lib.newest("history"), later = lib.laterList(), likes = lib.newest("likes"), lists = lib.newest("lists");
  const row = (rs) => scroller(rs.slice(0, 12).map((r) => videoCard(fromRef(r))));
  const page = el("div", {class: "ui-stack", "data-gap": "lg"}, heading("Library", el("a", {class: "ui-button", "data-variant": "outline", href: "/library/settings"}, icon("settings"), "Settings")),
    el("p", {class: "ui-muted", text: saved()}));
  if (h.length) page.append(shelf("History", row(h), "/library/history"));
  page.append(shelf("Playlists", el("div", {class: "vgrid small"}, lists.map(myListCard), el("button", {class: "newlist", type: "button", onclick: newList}, icon("plus"), "New playlist")), "/playlists"));
  if (later.length) page.append(shelf("Watch later", row(later), "/watch-later"));
  if (likes.length) page.append(shelf("Liked", row(likes), "/library/likes"));
  if (!h.length && !later.length && !likes.length && !lists.length) page.append(empty("library", "Your library is empty", "Videos you watch, like or save for later show up here."));
  return {title: "Library", node: page};
}
const myListCard = (l) => el("article", {class: "vcard"}, el("a", {class: "vcard-main", href: "/library/" + l.key}, el("span", {class: "thumb stack"}, l.videos[0] ? thumb({...fromRef(l.videos[0]), duration: 0}).firstChild : icon("queue"), el("span", {class: "badge"}, icon("queue"), plural(l.videos.length, "video"))), el("span", {class: "vcard-title", text: l.name})));
function newList() {
  const name = el("input", {class: "ui-input", maxlength: 60, id: "list-name", required: true});
  const d = dialog("New playlist", el("form", {id: "new-list", onsubmit: (e) => { e.preventDefault(); try { const id = lib.makeList(name.value); d.close(); go("/library/" + id); } catch (err) { fail(err); } }}, el("div", {class: "ui-field"}, el("label", {class: "ui-label", for: "list-name", text: "Name"}), name)), {actions: [button("Create", null, {variant: "primary", attrs: {type: "submit", form: "new-list"}})]});
  name.focus();
}
export async function playlists() {
  const f = el("input", {type: "file", accept: ".json,application/json", hidden: true, onchange: async () => {
    try {
      const refs = lib.readList(await f.files[0].text());
      say("Looking the videos up.");
      const found = [];
      for (const r of refs) { try { const d = await getVideo(r.ch, r.id); found.push({...r, title: d.title, name: d.profile.name, dur: d.duration, base: d.remote || ""}); } catch { /* not here, or gone */ } }
      if (!found.length) throw new Error("None of its videos are known to this node.");
      let name = f.files[0].name.replace(/\.json$/i, "").slice(0, 50) || "Playlist", n = 2;
      const base = name;
      while (lib.entries("lists").some((l) => l.name.toLowerCase() === name.toLowerCase())) name = `${base} ${n++}`;
      go("/library/" + lib.makeList(name, found));
      if (found.length < refs.length) say(`${refs.length - found.length} of ${refs.length} videos aren't available here and were left out.`);
    } catch (e) { fail(e); }
    f.value = "";
  }});
  return {title: "Playlists", node: el("div", {class: "ui-stack", "data-gap": "lg"}, heading("Your playlists", button("Bring in a file", () => f.click(), {variant: "outline", ico: "file"})), f, el("div", {class: "vgrid small"}, lib.newest("lists").map(myListCard), el("button", {class: "newlist", type: "button", onclick: newList}, icon("plus"), "New playlist")))};
}

// rows draws an ordered list of the viewer's videos with remove, and move when it has an order.
function rows(refs, {remove, move, href}) {
  const ol = el("ol", {class: "ui-media-list"});
  refs.forEach((r, i) => ol.append(videoRow(fromRef(r), {num: move ? i + 1 : null, href: href?.(r), sub: [r.name, r.dur ? " · " + dur(r.dur) : "", r.t && r.at ? " · " + ago(r.at) : ""],
    end: el("span", {class: "ui-cluster row-end"}, move && refs.length > 1 ? iconButton("Move or remove", "more", async (e) => {
      const v = await choose(e.currentTarget, {title: r.title, options: [i > 0 && {value: -1, label: "Move up"}, i > 1 && {value: -i, label: "Move to the top"}, i < refs.length - 1 && {value: 1, label: "Move down"}, {value: 0, label: "Remove"}].filter(Boolean)});
      if (v === null) return;
      if (v === 0) return remove(r);
      const n = [...refs];
      n.splice(i, 1);
      n.splice(i + v, 0, r);
      move(n);
    }) : iconButton("Remove " + r.title, "close", () => remove(r)))})));
  return ol;
}
const refHref = (list) => (r) => watchPath(r.ch, r.id) + "?list=" + list;

export async function watchLater() {
  const box = el("div");
  const draw = () => {
    const rs = lib.laterList();
    box.replaceChildren(rs.length ? rows(rs, {remove: (r) => { lib.remove("later", lib.refKey(r.ch, r.id)); draw(); }, move: (n) => { lib.orderLater(n.map((r) => lib.refKey(r.ch, r.id))); draw(); }, href: refHref("later")}) : empty("bookmark", "Nothing saved for later", "Use Save on a video, or the menu on any card."));
  };
  draw();
  const rs = lib.laterList();
  return {title: "Watch later", node: el("div", {class: "ui-stack", "data-gap": "lg"}, heading("Watch later", rs.length ? el("a", {class: "ui-button", "data-variant": "primary", href: refHref("later")(rs[0])}, icon("play"), "Play all") : null), box)};
}
export async function libraryPage([key]) {
  if (key === "settings") return settings();
  if (key === "history" || key === "likes") {
    const box = el("div"), hist = key === "history";
    const draw = () => { const rs = lib.newest(key); box.replaceChildren(rs.length ? rows(rs, {remove: (r) => { lib.remove(key, lib.refKey(r.ch, r.id)); draw(); }}) : empty(hist ? "history" : "thumb", hist ? "No history" : "Nothing liked yet", hist && !lib.pref("history") ? "History is off. You can turn it on in Settings." : "")); };
    draw();
    return {title: hist ? "History" : "Liked", node: el("div", {class: "ui-stack", "data-gap": "lg"}, heading(hist ? "History" : "Liked videos", hist ? button("Clear history", async () => { if (await confirm({title: "Clear your history?", body: "The places you stopped at are forgotten too.", confirmLabel: "Clear", tone: "danger"})) { lib.clear("history"); draw(); } }, {variant: "outline"}) : null), el("p", {class: "ui-muted", text: saved()}), box)};
  }
  if (key === "hidden") {
    const box = el("ul", {class: "ui-media-list"});
    const draw = () => { const hs = lib.newest("hidden"); box.replaceChildren(...(hs.length ? hs.map((c) => el("li", {class: "ui-media-row"}, el("span", {class: "ui-media-text"}, el("span", {class: "ui-media-title", text: c.name})), button("Show again", () => { lib.remove("hidden", c.key); draw(); }, {size: "sm"}))) : [empty("eye-off", "No hidden channels")])); };
    draw();
    return {title: "Hidden channels", node: el("div", {class: "ui-stack", "data-gap": "lg"}, heading("Hidden channels"), box)};
  }
  if (key === "shared") return sharedList();
  const l = lib.get("lists", key);
  if (!l) return {title: "Not found", node: empty("queue", "That playlist isn't in this library", "", el("a", {class: "ui-button", href: "/library", text: "Your library"}))};
  const box = el("div"), sub = el("p", {class: "ui-muted"});
  const draw = () => {
    const x = lib.get("lists", key);
    sub.textContent = `${plural(x.videos.length, "video")} · ${dur(x.videos.reduce((a, v) => a + v.dur, 0))} · only yours until you share it`;
    box.replaceChildren(x.videos.length ? rows(x.videos, {remove: (r) => { lib.setList(key, lib.get("lists", key).videos.filter((v) => !(v.ch === r.ch && v.id === r.id))); draw(); }, move: (n) => { lib.setList(key, n); draw(); }, href: refHref("my-" + key)}) : empty("queue", "This playlist is empty", "Add videos with Save on a video, or the menu on any card."));
  };
  draw();
  return {title: l.name, node: el("div", {class: "ui-stack", "data-gap": "lg"}, heading(l.name, l.videos.length ? el("a", {class: "ui-button", "data-variant": "primary", href: refHref("my-" + key)(l.videos[0])}, icon("play"), "Play all") : null,
    iconButton("Playlist options", "more", async (e) => {
      const v = await choose(e.currentTarget, {title: l.name, options: [l.videos.length > 1 && {value: "mix", label: "Shuffle"}, l.videos.length && {value: "share", label: "Share a copy", hint: "The link holds the list itself"}, l.videos.length && {value: "file", label: "Save as a file"}, {value: "name", label: "Rename"}, {value: "del", label: "Delete"}].filter(Boolean)});
      if (v === "mix") { const s = Math.floor(Math.random() * 1e6), x = shuffle(lib.get("lists", key).videos, s)[0]; go(refHref("my-" + key)(x) + "&mix=" + s); }
      if (v === "share") shareDialog({title: l.name, path: "/library/shared#" + pack(lib.get("lists", key)), note: "Anyone with the link can see the list and save a copy. Later changes aren't shared."});
      if (v === "file") saveFile("raytube-playlist.json", lib.exportList(key));
      if (v === "del" && await confirm({title: `Delete “${l.name}”?`, body: "The videos themselves stay.", confirmLabel: "Delete", tone: "danger"})) { lib.remove("lists", key); go("/library"); }
      if (v === "name") { const i = el("input", {class: "ui-input", value: l.name, maxlength: 60, "aria-label": "Name"}); const d = dialog("Rename playlist", el("form", {id: "ren", onsubmit: (ev) => { ev.preventDefault(); try { lib.renameList(key, i.value); d.close(); go("/library/" + key); } catch (err) { fail(err); } }}, i), {actions: [button("Save", null, {variant: "primary", attrs: {type: "submit", form: "ren"}})]}); i.select(); }
    })), sub, box)};
}
export function shuffle(list, seed) { // the same order for the same seed
  const a = [...list];
  let x = seed + 1;
  for (let i = a.length - 1; i > 0; i--) { x = (x * 48271) % 2147483647; const j = x % (i + 1); [a[i], a[j]] = [a[j], a[i]]; }
  return a;
}

const b64 = (s) => btoa(String.fromCharCode(...new TextEncoder().encode(s))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
function pack(l) { // channels once, then videos by number, so links stay short
  const chans = [...new Set(l.videos.map((v) => v.ch))];
  return b64(JSON.stringify({n: l.name, c: chans.map((c) => [c, l.videos.find((v) => v.ch === c).base || cleanBase(node?.node?.url) || (inSol ? "" : location.origin), l.videos.find((v) => v.ch === c).name]), v: l.videos.slice(0, 200).map((v) => [chans.indexOf(v.ch), v.id, v.title.slice(0, 80), Math.round(v.dur)])}));
}
async function sharedList() {
  let l = null;
  try {
    const d = JSON.parse(new TextDecoder().decode(Uint8Array.from(atob(location.hash.slice(1).replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0))));
    await getNode();
    const mine = new Set([location.origin, cleanBase(node?.node?.url)]);
    const videos = d.v.slice(0, 200).map(([i, id, title, sec]) => { const c = d.c[i] || [], base = cleanBase(c[1]); return {ch: c[0], id, title: String(title), name: String(c[2] || ""), dur: Number(sec) || 0, base: mine.has(base) ? "" : base}; }).filter((r) => channelID(r.ch) && videoID(r.id));
    if (videos.length) l = {name: String(d.n || "Shared playlist").slice(0, 60), videos};
  } catch { /* not a playlist */ }
  if (!l) return {title: "Playlist", node: empty("queue", "This link doesn't hold a playlist", "It may have been cut off when it was copied.")};
  return {title: l.name, node: el("div", {class: "ui-stack", "data-gap": "lg"}, heading(l.name, button("Save to your library", () => { try { go("/library/" + lib.makeList(l.name, l.videos)); say("Saved."); } catch (e) { fail(e); } }, {variant: "primary", ico: "plus"})),
    el("p", {class: "ui-muted", text: "Someone shared this list with you. Save it to play it here, or open the videos one by one on their own nodes."}),
    el("ol", {class: "ui-media-list"}, l.videos.map((r, i) => videoRow({...fromRef(r), thumb: ""}, {num: i + 1, href: (r.base || "") + watchPath(r.ch, r.id), sub: [r.name, " · " + dur(r.dur), r.base ? " · " + r.base.replace(/^https?:\/\//, "") : ""]}))))};
}

// --- settings ---
function setting(title, desc, value, options, onpick) {
  const v = el("span", {class: "ui-setting-value"});
  let now = value;
  const draw = () => { v.textContent = options.find((o) => o.value === now)?.label || ""; };
  draw();
  return el("button", {class: "ui-setting", type: "button", "data-chevron": true, onclick: async (e) => { const x = await choose(e.currentTarget, {title, options, value: now}); if (x !== null) { now = x; draw(); onpick(x); } }}, el("span", {class: "ui-setting-text"}, el("span", {class: "ui-setting-title", text: title}), desc ? el("span", {class: "ui-setting-desc", text: desc}) : null), v);
}
const toggle = (title, desc, k) => el("label", {class: "ui-setting"}, el("span", {class: "ui-setting-text"}, el("span", {class: "ui-setting-title", text: title}), desc ? el("span", {class: "ui-setting-desc", text: desc}) : null), el("input", {class: "ui-switch", type: "checkbox", role: "switch", checked: lib.pref(k), onchange: (e) => lib.setPref(k, e.target.checked)}));
const action = (title, desc, f, href) => el(href ? "a" : "button", {class: "ui-setting", type: href ? null : "button", href, "data-chevron": true, onclick: f}, el("span", {class: "ui-setting-text"}, el("span", {class: "ui-setting-title", text: title}), desc ? el("span", {class: "ui-setting-desc", text: desc}) : null));
const group = (title, ...rows) => el("section", {class: "ui-settings"}, el("h2", {class: "ui-settings-title", text: title}), el("div", {class: "ui-settings-group"}, rows));
async function settings() {
  const p = prefs.load();
  const file = el("input", {type: "file", accept: ".json,application/json", hidden: true, onchange: async () => { try { lib.importAll(await file.files[0].text()); say("Added to your library."); } catch (e) { fail(e); } file.value = ""; }});
  return {title: "Settings", node: el("div", {class: "ui-stack narrow", "data-gap": "lg"}, heading("Settings"), el("div", {},
    group("Playback", toggle("Play the next video by itself", "After a short countdown.", "autoplay"), toggle("Start playing right away", "When you open a video from inside RayTube. Links from elsewhere always wait for you.", "startPlaying"),
      setting("Quality", "A lower limit saves data for you and bandwidth for the node.", lib.pref("quality"), [{value: 0, label: "Automatic"}, {value: 1080, label: "Up to 1080p"}, {value: 720, label: "Up to 720p"}, {value: 480, label: "Up to 480p"}, {value: -1, label: "Save data"}], (v) => lib.setPref("quality", v)),
      setting("Caption size", "", lib.pref("captionSize"), [{value: "s", label: "Small"}, {value: "m", label: "Medium"}, {value: "l", label: "Large"}], (v) => lib.setPref("captionSize", v))),
    group("What you see", setting("Sensitive videos", "Marked by their creators.", lib.pref("sensitive"), [{value: "blur", label: "Cover them"}, {value: "hide", label: "Leave them out"}, {value: "show", label: "Show them"}], (v) => lib.setPref("sensitive", v)), action("Hidden channels", "", null, "/library/hidden"),
      setting("Theme", "", p.theme, [{value: "auto", label: "Match device"}, {value: "light", label: "Light"}, {value: "dark", label: "Dark"}], (v) => prefs.set("theme", v)), setting("Text size", "", p.text, [{value: "default", label: "Normal"}, {value: "large", label: "Large"}, {value: "larger", label: "Larger"}], (v) => prefs.set("text", v))),
    group("Your data", toggle("Keep a history", "Also remembers where you stopped. " + saved(), "history"), action("Save a copy", "Follows, playlists, history and settings in one file.", () => saveFile("raytube-library.json", lib.exportAll())), action("Bring in a copy", "Adds to what is already here.", () => file.click()))), file)};
}

// --- channel and playlist ---
export async function channel([ref], q) {
  const d = await getChannel(ref);
  const ch = d.channel, base = d.remote || (d.info.hosted === false && !d.videos.some((v) => v.here) ? "" : ""), p = d.profile;
  const tab = q.get("tab") || "videos";
  const tabs = [["videos", "Videos"], d.playlists.length && ["playlists", "Playlists"], d.live.length && ["live", "Live"], ["about", "About"]].filter(Boolean);
  const me = {id: ch, name: p.name, handle: p.handle, base: d.remote || (d.info.hosted ? "" : cleanBase(d.endpoints[0])), avatar: !!p.avatar};
  const hidden = !!lib.get("hidden", ch);
  const head = el("header", {class: "ch-head"}, p.banner ? el("img", {class: "ch-banner", src: `${base}/c/${ch}/art/banner.jpg`, alt: "", onerror: (e) => e.target.remove()}) : null,
    el("div", {class: "ch-row"}, avatar(ch, p.name, p.avatar, base, "xl"), el("div", {class: "ch-text"}, el("h1", {text: p.name}), el("p", {class: "ui-muted", text: `@${p.handle} · ${plural(d.total, "video")}`}), p.description ? el("p", {class: "clamp2", text: p.description}) : null),
      el("div", {class: "ui-actions"}, d.info.hosted && inSol ? el("a", {class: "ui-button", href: "/studio", text: "Manage in Studio"}) : followButton(me), button("Share", () => shareDialog({title: p.name, path: "/c/" + ch, base: d.remote}), {variant: "outline", ico: "share"}),
        iconButton("More", "more", async (e) => {
          const v = await choose(e.currentTarget, {title: p.name, options: [{value: "id", label: "Copy channel ID"}, !d.remote && {value: "rss", label: "RSS feed"}, {value: "hide", label: hidden ? "Stop hiding this channel" : "Hide this channel", hint: "Only for you"}, !d.remote && {value: "report", label: "Report this channel"}].filter(Boolean)});
          if (v === "id") copy(ch, "Channel ID copied.");
          if (v === "rss") copy((node?.node?.url || location.origin) + `/c/${ch}/feed.xml`, "Feed address copied. Paste it into a feed reader or podcast app.");
          if (v === "hide") { hidden ? lib.remove("hidden", ch) : lib.put("hidden", ch, {name: p.name}); go("/c/" + ch); }
          if (v === "report") reportDialog({kind: "channel", channel: ch, title: p.name});
        }))));
  const nav = el("nav", {class: "ui-tablinks", "aria-label": "Channel"}, tabs.map(([k, t]) => el("a", {href: `/c/${ch}` + (k === "videos" ? "" : "?tab=" + k), "aria-current": k === tab ? "page" : null, text: t})));
  const body = el("div");
  if (d.closed) body.append(el("div", {class: "ui-alert", "data-tone": "warning"}, icon("warning"), el("p", {text: typeof d.closed === "object" && d.closed.moved ? "This channel has moved to another node and continues there." : "This channel is closed."})));
  if (tab === "playlists") body.append(el("div", {class: "vgrid"}, d.playlists.map(playlistCard)));
  else if (tab === "live") body.append(el("div", {class: "vgrid"}, d.live.map(liveCard)));
  else if (tab === "about") body.append(aboutChannel(d, base));
  else if (!d.videos.length) body.append(empty("video", "No videos yet"));
  else {
    const list = el("div");
    const sorts = d.total > 3 && !d.remote ? chips([{value: "", label: "Newest"}, {value: "plays", label: "Most played"}, {value: "old", label: "Oldest"}], "", async (s) => { try { const u = `/api/channel/${ch}?sort=${s}`, f = el("div"); pages(f, await api(u), u, {noChannel: true}); list.replaceChildren(f); } catch (e) { fail(e); } }, "Order") : null;
    if (hidden) body.append(el("p", {class: "ui-muted", text: "You're hiding this channel, so its videos are left out."}));
    pages(list, d, `/api/channel/${ch}`, {noChannel: true});
    add(body, [sorts, list]);
  }
  return {title: p.name, node: el("div", {class: "ui-stack", "data-gap": "lg"}, head, nav, body), channel: ch};
}
function aboutChannel(d) {
  const p = d.profile;
  return el("div", {class: "ui-stack narrow", "data-gap": "lg"}, p.description ? el("p", {class: "pre"}, linked(p.description)) : null,
    p.support ? el("section", {class: "ui-card"}, el("h2", {text: "Support this creator"}), el("p", {class: "pre"}, linked(p.support)), el("p", {class: "ui-hint", text: "RayTube takes no part in this and no share of it."})) : null,
    p.links?.length ? el("section", {}, el("h2", {text: "Links"}), el("ul", {class: "links"}, p.links.map((l) => el("li", {}, icon("link"), /^https?:\/\//.test(l.url) ? el("a", {href: l.url, rel: "noopener noreferrer nofollow", target: "_blank", text: l.label || l.title || l.url}) : l.url)))) : null,
    el("section", {}, el("h2", {text: "Where it lives"}), el("p", {class: "ui-muted", text: "The channel belongs to whoever holds its key, not to a node. These addresses serve it, and any of them will do."}), el("ul", {class: "links"}, d.endpoints.length ? d.endpoints.map((u) => el("li", {}, icon("server"), el("code", {text: u}), iconButton("Copy", "copy", () => copy(`${u}/c/${d.channel}`, "Link copied.")))) : el("li", {text: "No public address yet."}))),
    el("section", {}, el("h2", {text: "Channel ID"}), el("p", {class: "id"}, el("code", {text: d.channel}), iconButton("Copy channel ID", "copy", () => copy(d.channel))), el("p", {class: "ui-hint", text: "Everything the channel publishes is signed with the key this ID names, so a copy on another node can't be changed without it showing."})));
}

export async function playlist([ch, pid]) {
  const d = await getPlaylist(ch, pid), p = d.playlist;
  const href = (l) => watchPath(l.channel, l.id) + "?list=" + pid;
  return {title: p.title, node: el("div", {class: "ui-stack", "data-gap": "lg"}, el("header", {class: "pl-head"}, d.videos[0] ? thumb({...d.videos[0], duration: 0}) : null, el("div", {}, el("p", {class: "ui-eyebrow", text: "Playlist"}), el("h1", {text: p.title}), el("p", {class: "ui-muted"}, el("a", {href: "/c/" + ch, text: p.channel_name || d.profile.name}), ` · ${plural(d.videos.length, "video")} · ${dur(d.videos.reduce((a, v) => a + v.duration, 0))}`), p.description ? el("p", {class: "pre"}, linked(p.description)) : null,
    el("div", {class: "ui-actions"}, d.videos.length ? el("a", {class: "ui-button", "data-variant": "primary", href: href(d.videos[0])}, icon("play"), "Play all") : null, d.videos.length > 1 ? button("Shuffle", () => { const s = Math.floor(Math.random() * 1e6); go(href(shuffle(d.videos, s)[0]) + "&mix=" + s); }, {ico: "shuffle"}) : null,
      button("Save", () => { try { lib.makeList(p.title, d.videos.map(refOf)); say("Saved a copy to your library."); } catch (e) { fail(e); } }, {variant: "outline", ico: "plus"}), button("Share", () => shareDialog({title: p.title, path: `/p/${ch}/${pid}`, base: d.remote}), {variant: "outline", ico: "share"})))),
    el("ol", {class: "ui-media-list"}, d.videos.map((l, i) => videoRow(l, {num: i + 1, href: href(l)}))))};
}

// --- about this node ---
export async function about() {
  const d = await getNode(), n = d.node;
  const q = (t, ...ps) => el("details", {class: "ui-disclosure"}, el("summary", {text: t}), el("div", {}, ps.map((p) => el("p", {}, p))));
  return {title: "About " + n.name, node: el("div", {class: "ui-stack narrow", "data-gap": "lg"}, heading(n.name), n.about ? el("p", {class: "pre"}, linked(n.about)) : null,
    el("p", {class: "ui-lede", text: "This is one RayTube node: a computer that somebody runs to publish their own videos. There is no company in the middle, and no central list of nodes."}),
    n.channels.length ? shelf("Channels from here", scroller(n.channels.map((c) => channelTile({id: c.channel, name: c.name, handle: c.handle, avatar: c.avatar, videos: c.videos})))) : null,
    n.peers?.length ? el("section", {}, el("h2", {text: "Nodes it follows"}), el("ul", {class: "links"}, n.peers.map((p) => el("li", {}, icon("node"), el("a", {href: p.url, rel: "noopener noreferrer", text: p.name || p.url}))))) : null,
    el("section", {class: "ui-stack", "data-gap": "xs"}, el("h2", {text: "Good to know"}),
      q("What does this node know about me?", "The usual minimum: your browser asks it for pages and pieces of video, so it sees that request. It counts plays without keeping who played what. What you follow, like, save and watch stays in " + (inSol ? "your own Sol." : "this browser."), d.onion ? "Its address is a Tor onion service, so it can't see where you are, and nobody in between can see what you watch." : "If a video also plays from another node, that node sees the request too. Watching through Tor hides your address from all of them."),
      q("Why does a video sometimes take a moment, or not play?", "Each video comes from the creator's own connection, not from a data centre. When many people watch at once, or that computer is off, RayTube switches to a mirror: another node that keeps a copy. A video with no mirror comes back when its node does." + (d.mirrors ? ` This node mirrors ${plural(d.mirrors, "channel")} for others.` : "")),
      q("Can a mirror change a video?", "No. The creator signs the list of files with their channel's key, and your browser checks each piece it gets against that list. A changed piece is refused and another copy is tried. On an iPhone the system plays the video itself, so only the list is checked there."),
      q("How much data does it use?", "About 0.3 GB an hour at 360p, 1 GB at 720p and 2 GB at 1080p. It follows your connection and the size of the player. You can set a limit in Settings."),
      q("How do I remove or report something?", "Only the creator can take a video down, and the person running this node decides what it shows. Report on a video or channel goes to them, and to nobody else."),
      q("Can I have my own?", el("span", {}, "Yes. RayTube is free software (AGPL-3.0). Install it from ", el("a", {href: "https://github.com/apv022/raytube", rel: "noopener", text: "its source page"}), ", publish from your own computer, and follow this node or any other. You don't need anybody's permission or domain."))),
    n.url ? el("p", {class: "id"}, el("code", {text: n.url}), iconButton("Copy this node's address", "copy", () => copy(n.url))) : null)};
}
