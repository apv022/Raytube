// Tiles and rows for videos, livestreams, channels and playlists, with their menus.
import {el, icon, iconButton, button, dur, spoken, ago, when, plural, count, mediaURL, watchPath, cleanBase, dialog, say, fail, copy, inSol} from "./lib.js";
import * as lib from "./library.js";
import {choose} from "../ui/js/choice.js";

export const refOf = (l) => ({ch: l.channel, id: l.id, title: l.title, name: l.channel_name, dur: l.duration, av: l.avatar, base: l.base || (l.here ? "" : cleanBase(l.endpoint))});
// A row of the library in the shape of a listing.
export const fromRef = (r) => ({channel: r.ch, id: r.id, title: r.title || "Video", channel_name: r.name, avatar: r.av, duration: r.dur, here: !r.base, endpoint: r.base, thumb: "thumb.jpg"});

export const hiddenByViewer = (l) => !!lib.get("hidden", l.channel) || (l.sensitive && lib.pref("sensitive") === "hide");

export function avatar(ch, name, has, base, size) {
  const e = el("span", {class: "ui-art", "data-shape": "round", "data-size": size}, el("b", {text: (name || "?").trim().slice(0, 1).toUpperCase()}));
  if (has) e.append(el("img", {src: `${base || ""}/c/${ch}/art/avatar.jpg`, alt: "", loading: "lazy", onerror: (ev) => ev.target.remove()}));
  return e;
}
export function thumb(l, extra) {
  const base = l.here ? "" : cleanBase(l.endpoint), h = lib.get("history", lib.refKey(l.channel, l.id));
  const veil = l.sensitive && lib.pref("sensitive") !== "show";
  const t = el("span", {class: "thumb", "data-veil": veil},
    l.thumb && !veil ? el("img", {src: mediaURL(base, l.channel, l.id, l.thumb), alt: "", loading: "lazy", decoding: "async", onerror: (e) => e.target.remove()}) : icon(veil ? "eye-off" : "video"),
    veil ? el("span", {class: "veil", text: "Sensitive"}) : null,
    l.duration ? el("span", {class: "badge", "aria-label": spoken(l.duration), text: dur(l.duration)}) : null, extra);
  if (h && l.duration && h.t > 3) { const i = el("i", {class: "seen"}); i.style.setProperty("--w", Math.min(100, (h.t / l.duration) * 100) + "%"); t.append(i); }
  return t;
}

export async function videoMenu(anchor, l, more = {}) {
  const ref = refOf(l), later = !!lib.get("later", lib.refKey(ref.ch, ref.id));
  const v = await choose(anchor, {title: l.title, options: [
    {value: "later", label: later ? "Remove from Watch later" : "Watch later"}, {value: "list", label: "Add to a playlist…"}, {value: "link", label: "Copy link"},
    ...(more.options || []), {value: "hide", label: `Hide @${l.handle || l.channel_name}`, hint: "Only for you"}]});
  if (v === "later") say(lib.toggleLater(ref) ? "Added to Watch later." : "Removed from Watch later.");
  else if (v === "list") listDialog(ref);
  else if (v === "link") copy(shareURL(watchPath(l.channel, l.id), l.here ? "" : cleanBase(l.endpoint)), "Link copied.");
  else if (v === "hide") { lib.put("hidden", l.channel, {name: l.channel_name || l.handle}); say(`Hidden. You can bring it back in Library, Hidden channels.`); more.onhide?.(); }
  else if (v) more.pick?.(v);
}

// The address to give to other people: this node's public one, never the private Sol one.
let node = {url: ""};
export const setNode = (n) => { node = n; };
export function shareURL(path, base) {
  if (base) return base + path;
  if (node.url) return node.url + path;
  return inSol ? "" : location.origin + path;
}

export function listDialog(ref) {
  const box = el("div", {class: "ui-stack", "data-gap": "sm"});
  const name = el("input", {class: "ui-input", maxlength: 60, placeholder: "New playlist", "aria-label": "New playlist name"});
  const draw = () => box.replaceChildren(...lib.newest("lists").map((l) => {
    const c = el("input", {type: "checkbox", checked: lib.inList(l.key, ref), onchange: () => lib.toggleInList(l.key, ref)});
    return el("label", {class: "ui-check"}, c, el("span", {text: `${l.name} (${l.videos.length})`}));
  }));
  draw();
  dialog("Add to a playlist", [box, el("form", {class: "ui-input-group", onsubmit: (e) => {
    e.preventDefault();
    try { lib.makeList(name.value, [ref]); name.value = ""; draw(); } catch (err) { fail(err); }
  }}, name, el("button", {class: "ui-button", type: "submit", text: "Create"}))]);
}

export function videoCard(l, opts = {}) {
  const card = el("article", {class: "vcard"},
    el("a", {class: "vcard-main", href: opts.href || watchPath(l.channel, l.id)}, thumb(l),
      el("span", {class: "vcard-title", text: l.title})),
    el("div", {class: "vcard-meta"},
      opts.noChannel ? null : el("a", {class: "vcard-who", href: "/c/" + l.channel}, avatar(l.channel, l.channel_name, l.avatar, l.here || !l.endpoint ? "" : cleanBase(l.endpoint), "xs"), el("span", {text: l.channel_name || "@" + l.handle})),
      el("span", {class: "vcard-sub"}, [l.views != null && l.views > 0 && plural(l.views, "play"), l.published && el("time", {datetime: l.published, title: when(l.published), text: ago(l.published)}), l.kind === "replay" && "Stream replay", (l.captions || []).length && el("span", {class: "ui-media-tag", text: "CC", title: "Has captions"})]
        .filter(Boolean).flatMap((x, i) => (i ? [" · ", x] : [x])))),
    iconButton("More about " + l.title, "more", (e) => videoMenu(e.currentTarget, l, {onhide: () => card.remove(), ...opts.menu}), {class: "ui-button ui-icon-button vcard-more"}));
  return card;
}
export const grid = (vs, opts) => el("div", {class: "vgrid"}, vs.filter((l) => !hiddenByViewer(l)).map((l) => videoCard(l, opts)));

export function videoRow(l, {num, end, href, sub, current} = {}) {
  return el("li", {class: "ui-media-row vrow", "aria-current": current ? "true" : null}, num != null ? el("span", {class: "ui-media-num", text: num}) : null,
    el("a", {class: "ui-media-main", href: href || watchPath(l.channel, l.id)}, thumb(l),
      el("span", {class: "ui-media-text"}, el("span", {class: "ui-media-title", text: l.title}), el("span", {class: "ui-media-sub"}, sub || [l.channel_name || "@" + (l.handle || ""), l.published ? " · " + ago(l.published) : ""]))), end);
}

export function liveCard(x) {
  const on = x.state === "live", base = x.here ? "" : cleanBase(x.endpoint);
  return el("article", {class: "vcard"}, el("a", {class: "vcard-main", href: base + `/l/${x.channel}/${x.id}`, rel: base ? "noopener" : null},
    el("span", {class: "thumb live-thumb"}, icon("live"), el("span", {class: "badge", "data-live": on, text: on ? "Live" : "Soon"})), el("span", {class: "vcard-title", text: x.title})),
    el("div", {class: "vcard-meta"}, el("a", {class: "vcard-who", href: "/c/" + x.channel}, avatar(x.channel, x.channel_name, x.avatar, base, "xs"), el("span", {text: x.channel_name || "@" + x.handle})),
      el("span", {class: "vcard-sub", text: on ? "Live now" : x.scheduled ? "Starts " + new Date(x.scheduled).toLocaleString(undefined, {dateStyle: "medium", timeStyle: "short"}) : "Upcoming"})));
}

export function channelTile(c, base) {
  return el("div", {class: "ui-tile", "data-shape": "round"}, el("a", {class: "ui-tile-main", href: "/c/" + (c.id || c.key)}, avatar(c.id || c.key, c.name, c.avatar, base, "lg"),
    el("span", {class: "ui-tile-title", text: c.name}), el("span", {class: "ui-tile-sub", text: c.videos != null ? plural(c.videos, "video") : "@" + c.handle})));
}

export function playlistCard(p) {
  const base = p.here ? "" : cleanBase(p.endpoint);
  return el("article", {class: "vcard"}, el("a", {class: "vcard-main", href: `/p/${p.channel}/${p.id}`},
    el("span", {class: "thumb stack"}, p.first && p.thumb ? el("img", {src: mediaURL(base, p.channel, p.first, p.thumb), alt: "", loading: "lazy", onerror: (e) => e.target.remove()}) : icon("queue"), el("span", {class: "badge"}, icon("queue"), plural(p.count, "video"))),
    el("span", {class: "vcard-title", text: p.title})), el("div", {class: "vcard-meta"}, el("span", {class: "vcard-sub", text: `Playlist · ${p.channel_name}`})));
}

export function followButton(c, {onchange} = {}) { // c: {id, name, handle, base, avatar}
  const b = button("", () => {
    if (lib.get("follows", c.id)) { lib.remove("follows", c.id); say(`Unfollowed ${c.name}.`); }
    else { lib.put("follows", c.id, {name: c.name, handle: c.handle, base: c.base || "", avatar: c.avatar}); say(`Following ${c.name}. New videos show under Following.`); }
    draw();
    onchange?.();
  }, {attrs: {class: "ui-button follow"}});
  const draw = () => {
    const on = !!lib.get("follows", c.id);
    b.setAttribute("aria-pressed", String(on));
    b.dataset.variant = on ? "tonal" : "primary";
    b.replaceChildren(on ? icon("check") : icon("plus"), on ? "Following" : "Follow");
  };
  draw();
  return b;
}
export const empty = (ico, title, text, ...actions) => el("div", {class: "ui-empty"}, icon(ico), el("h2", {text: title}), text ? el("p", {text}) : null, actions.length ? el("div", {class: "ui-actions"}, actions) : null);
export {count};
