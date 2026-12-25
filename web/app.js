// The public pages: one shell, a small router and the views. No framework, no build step and no
// request to anybody but the nodes that serve the videos.
import {el, icon, inSol, iconButton, HTTPError, fail} from "./lib.js";
import * as lib from "./library.js";
import {avatar, empty, setNode} from "./cards.js";
import {getNode} from "./data.js";
import * as views from "./views.js";
import {watch} from "./watch.js";
import {live} from "./live.js";

const RT = (window.RT = {});
const main = document.getElementById("main"), H = views.homePath;
const NAV = [[H, "Home", "home"], ["/search", "Explore", "search"], ["/following", "Following", "heart"], ["/library", "Library", "library"]];

const ROUTES = [
  [/^\/(?:watch)?$/, views.home, "home"], [/^\/search$/, views.explore, "search"], [/^\/(?:following|subscriptions)$/, views.following, "following"],
  [/^\/library$/, views.library, "library"], [/^\/library\/([^/]+)$/, views.libraryPage, "library"], [/^\/watch-later$/, views.watchLater, "library"], [/^\/playlists$/, views.playlists, "library"],
  [/^\/about$/, views.about, "about"], [/^\/c\/([^/]+)$/, views.channel, "channel"], [/^\/p\/([^/]+)\/([^/]+)$/, views.playlist, "playlist"],
  [/^\/w\/([^/]+)\/([^/]+)$/, watch, "watch"], [/^\/l\/([^/]+)\/([^/]+)$/, live, "live"],
];
const match = (path) => { for (const [re, view, page] of ROUTES) { const m = re.exec(path); if (m) return {view, page, args: m.slice(1).map(decodeURIComponent)}; } return null; };

let now = null, run = 0;
const scrolls = new Map();
history.scrollRestoration = "manual";
const stateKey = () => history.state?.k || "first";

async function show({playing = false, back = false} = {}) {
  const id = ++run, r = match(location.pathname) || {view: async () => { throw new HTTPError(404); }, page: "missing", args: []};
  const ac = new AbortController(), later = [];
  main.setAttribute("aria-busy", "true");
  document.documentElement.toggleAttribute("data-loading", true);
  let out;
  try {
    out = await r.view(r.args, new URLSearchParams(location.search), {signal: ac.signal, go, playing, after: (f) => later.push(f)});
  } catch (e) {
    if (e.name === "AbortError") return;
    const gone = e instanceof HTTPError && e.status === 404;
    if (!gone) console.error(e);
    out = {title: gone ? "Not found" : "Something went wrong", node: empty(gone ? "search" : "offline", gone ? "This isn't here" : "Couldn't load this page", gone ? "It may have been taken down or made private, or this node doesn't know it. If you have a link to the node it lives on, paste it in Explore." : e.message,
      gone ? el("a", {class: "ui-button", href: "/search", text: "Explore"}) : el("button", {class: "ui-button", type: "button", text: "Try again", onclick: () => show()}))};
  }
  if (id !== run) { ac.abort(); out.destroy?.(); return; }
  if (out.redirect) return go(out.redirect, {replace: true});
  now?.ac.abort();
  now?.destroy?.();
  now = {ac, destroy: out.destroy};
  RT.page = r.page;
  document.title = out.title + " · RayTube";
  document.body.dataset.page = r.page;
  main.toggleAttribute("data-wide", !!out.wide);
  main.replaceChildren(out.node);
  main.removeAttribute("aria-busy");
  document.documentElement.removeAttribute("data-loading");
  later.forEach((f) => f());
  nav(r.page);
  scrollTo(0, back ? scrolls.get(stateKey()) || 0 : 0);
  if (id > 1 && !back) { const h = main.querySelector("h1"); if (h && !main.contains(document.activeElement)) { h.tabIndex = -1; h.focus({preventScroll: true}); } }
}
export function go(path, {replace, playing} = {}) {
  scrolls.set(stateKey(), scrollY);
  history[replace ? "replaceState" : "pushState"]({k: Date.now() + "" + Math.random()}, "", path);
  show({playing});
}
views.setGo(go);
addEventListener("popstate", () => { for (const d of document.querySelectorAll("dialog[open]")) d.close(); show({back: true}); });
addEventListener("scroll", () => scrolls.set(stateKey(), scrollY), {passive: true});
document.addEventListener("click", (e) => {
  const a = e.target.closest?.("a[href]");
  if (!a || e.defaultPrevented || e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || a.target || a.hasAttribute("download") || a.origin !== location.origin || !match(a.pathname)) return;
  e.preventDefault();
  a.closest("dialog")?.close();
  if (a.pathname + a.search === location.pathname + location.search && !a.hash) return show();
  go(a.pathname + a.search + a.hash, {playing: a.pathname.startsWith("/w/")});
});

function nav(page) {
  const on = (a) => a.dataset.nav === page || (page === "channel" && a.pathname === location.pathname), all = [...document.querySelectorAll("[data-nav]")];
  if (location.pathname === "/library/settings" && document.getElementById("rail-foot").offsetParent) page = "settings";
  for (const a of all) on(a) ? a.setAttribute("aria-current", "page") : a.removeAttribute("aria-current");
  for (const i of document.querySelectorAll("form.search input")) if (document.activeElement !== i) i.value = page === "search" ? new URLSearchParams(location.search).get("q") || "" : "";
}
const pages = {[H]: "home", "/search": "search", "/following": "following", "/library": "library", "/about": "about", "/library/settings": "settings"};
function link(href, text, ico, small) { return el("a", {href, "data-nav": pages[href] || ""}, icon(ico), el("span", {text})); }
function follows() {
  const f = lib.follows().slice(0, 12);
  document.getElementById("rail-follows").replaceChildren(...(f.length ? [el("p", {class: "ui-eyebrow", text: "Following"}), ...f.map((c) => el("a", {href: "/c/" + c.key, "data-nav": ""}, avatar(c.key, c.name, c.avatar, c.base, "xs"), el("span", {text: c.name})))] : []));
}
document.getElementById("rail-nav").append(...NAV.map(([h, t, i]) => link(h, t, i)));
document.getElementById("tabbar").append(...NAV.map(([h, t, i]) => link(h, t, i)));
document.getElementById("rail-foot").prepend(link("/about", "About this node", "server"), link("/library/settings", "Settings", "settings"));
for (const f of document.querySelectorAll("form.search")) {
  f.querySelector("button").append(icon("search"));
  f.addEventListener("submit", (e) => { e.preventDefault(); const q = f.querySelector("input"); q.blur(); go("/search" + (q.value.trim() ? "?q=" + encodeURIComponent(q.value.trim()) : "")); });
}
for (const a of document.querySelectorAll(".ui-rail-brand")) a.setAttribute("href", H);
document.addEventListener("keydown", (e) => { if (e.key === "/" && !e.defaultPrevented && !e.target.closest?.("input, textarea, select") && !document.querySelector("dialog[open]")) { const q = [...document.querySelectorAll("form.search input")].find((i) => i.offsetParent); if (q) { e.preventDefault(); q.focus(); q.select(); } } });
lib.onChange((k) => { if (k === "follows" || k === "other") follows(); });
follows();
getNode().then((d) => { setNode(d.node); for (const e of document.querySelectorAll("[data-node]")) e.textContent = d.node.name; }).catch(() => {});
show();
