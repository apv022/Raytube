// RayTube Studio: the creator's and operator's pages. They reach only this app's own studio
// routes, which the public listener never serves. Text from the server is put in the page as text,
// never as HTML.
import {el, add, icon, act, S, refresh, fail, empty, confirm, button} from "./common.js";
import {videos, video, addDialog} from "./videos.js";
import {live, stream} from "./live.js";
import {channels, channel} from "./channels.js";
import {comments} from "./comments.js";
import {network} from "./network.js";
import {node, setup, reach, backup, devices} from "./node.js";
import * as uploads from "./uploads.js";

const main = document.getElementById("main");
const NAV = [["videos", "Videos", "video"], ["live", "Live", "live"], ["comments", "Comments", "comment"], ["channels", "Channels", "user"], ["network", "Network", "node"], ["node", "This node", "server"]];
const ROUTES = {videos: [videos, "videos"], upload: [videos, "videos"], video: [video, "videos"], live: [(a) => (a.length ? stream(a) : live()), "live"], comments: [comments, "comments"], channels: [channels, "channels"], channel: [channel, "channels"],
  network: [network, "network"], following: [network, "network"], node: [node, "node"], settings: [node, "node"], reach: [reach, "node"], backup: [backup, "node"], devices: [devices, "node"], setup: [setup, "node"]};

for (const [id, t, i] of NAV) {
  const a = (label = t) => el("a", {href: "#/" + id, "data-id": id}, icon(i), el("span", {text: label}));
  document.getElementById("rail-nav").append(a());
  if (id !== "network") document.getElementById("tabbar").append(a(id === "node" ? "Node" : t));
}
document.getElementById("rail-foot").append(el("a", {href: "/watch"}, icon("play"), el("span", {text: "Watch RayTube"})));

let now = null, run = 0;
async function show() {
  const id = ++run, [name, ...args] = location.hash.replace(/^#\/?/, "").split("/").map(decodeURIComponent), [page, nav] = ROUTES[name] || ROUTES.videos;
  main.setAttribute("aria-busy", "true");
  let out;
  try { out = await page(args.filter(Boolean)); } catch (e) { console.error(e); out = {node: empty("offline", "Couldn't load this page", e.message, button("Try again", show))}; }
  if (id !== run) return out.destroy?.();
  now?.destroy?.();
  now = out;
  main.replaceChildren();
  add(main, [el("div", {class: "ui-stack", "data-gap": "lg"}, out.node)]);
  main.removeAttribute("aria-busy");
  for (const a of document.querySelectorAll("[data-id]")) a.dataset.id === nav ? a.setAttribute("aria-current", "page") : a.removeAttribute("aria-current");
  document.title = (main.querySelector("h1")?.textContent || "Studio") + " · RayTube Studio";
  if (id > 1 && shown !== location.hash) { scrollTo(0, 0); const h = main.querySelector("h1"); if (h) { h.tabIndex = -1; h.focus({preventScroll: true}); } }
  shown = location.hash;
  if (name === "upload" && S.channels.length) addDialog();
  badge();
}
let shown = "";
const dirty = () => !!main.querySelector("form[data-dirty]");
let from = location.hash;
addEventListener("hashchange", async () => {
  if (dirty() && from !== location.hash) {
    const to = location.hash;
    history.replaceState(null, "", from);
    if (!(await confirm("Leave without saving?", "Your changes on this page are lost.", "Leave"))) return;
    main.querySelector("form[data-dirty]")?.removeAttribute("data-dirty");
    history.pushState(null, "", to);
  }
  from = location.hash;
  show();
});
addEventListener("beforeunload", (e) => { if (dirty()) e.preventDefault(); });
// go() to the page already open draws it again with what changed.
addEventListener("click", (e) => { const a = e.target.closest?.("a[href^='#/']"); if (a && a.getAttribute("href") === location.hash && !dirty()) show(); });
addEventListener("studio:go", (e) => { if (location.hash === e.detail) show(); else location.hash = e.detail; });

async function badge() {
  try { const [h, r] = await Promise.all([act("comments", {held: true}), act("reports", {state: "open"})]); S.held = h.length; S.reports = r.length; } catch { return; }
  for (const a of document.querySelectorAll('[data-id="comments"]')) { a.querySelector(".ui-badge")?.remove(); if (S.held + S.reports) a.append(el("span", {class: "ui-badge", "aria-label": `${S.held + S.reports} waiting`, text: S.held + S.reports})); }
}
// Studio events redraw the parts that show them, at most every 2 seconds.
let pending = 0;
const es = new EventSource("/api/events");
for (const t of ["video", "progress", "remote", "stream", "catalog", "deleted", "comment", "report", "offer", "asker"]) es.addEventListener(t, () => {
  if (t === "comment" || t === "report") badge();
  if (t === "offer") refresh().catch(() => {});
  if (pending || !now?.on?.includes(t)) return;
  pending = setTimeout(() => {
    pending = 0;
    if (document.querySelector("dialog[open], .ui-choice") || dirty() || main.querySelector("form :focus")) return;
    now?.refresh ? now.refresh().catch(() => {}) : show();
  }, 2000);
});
uploads.setDone(() => { if (now?.refresh) now.refresh().catch(() => {}); });

(async () => {
  try { await refresh(); S.status = await act("status"); } catch (e) { return main.replaceChildren(empty("offline", "RayTube isn't answering", e.message, button("Try again", () => location.reload()))); }
  uploads.leftovers();
  if (!S.settings.setup_done && !S.channels.length && !/^#\/?\w/.test(location.hash)) { history.replaceState(null, "", "#/setup"); from = "#/setup"; }
  show();
})();
