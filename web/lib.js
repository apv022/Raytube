// Small helpers every page uses. Text from catalogs, comments and chats is only ever put in the
// page as text, never as HTML.
import {icon as kitIcon} from "../ui/js/icon.js";
import {toast} from "../ui/js/toast.js";

export const inSol = document.body.hasAttribute("data-sol-watch");
// The owner's session is needed only on the private origin, never on a mirror's.
export const credentials = inSol ? "same-origin" : "omit";

export function el(tag, attrs, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k === "class") e.className = v;
    else if (k === "text") e.textContent = v;
    else if (k === "value") e.value = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else e.setAttribute(k, v === true ? "" : String(v));
  }
  add(e, kids);
  return e;
}
export function add(e, kids) {
  for (const k of [kids].flat(3)) if (k != null && k !== false) e.append(k instanceof Node ? k : document.createTextNode(String(k)));
  return e;
}

const sprite = new URL("icons.svg", import.meta.url).href;
const own = new Set("video live comment share expand shrink theater volume mute captions pip flag server globe bookmark history rss link shield thumb node scissors chapters back10 forward10 broadcast code".split(" "));
export function icon(name) {
  if (!own.has(name)) return kitIcon(name);
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  s.setAttribute("class", "ui-icon");
  s.setAttribute("aria-hidden", "true");
  const u = document.createElementNS("http://www.w3.org/2000/svg", "use");
  u.setAttribute("href", sprite + "#" + name);
  s.append(u);
  return s;
}
export const swapIcon = (b, name) => { if (b.dataset.icon !== name) { b.dataset.icon = name; b.querySelector("svg")?.replaceWith(icon(name)); } };

export const button = (label, onclick, {variant, ico, size, tone, attrs} = {}) =>
  el("button", {class: "ui-button", type: "button", "data-variant": variant, "data-size": size, "data-tone": tone, onclick, ...attrs}, ico && icon(ico), label);
export const iconButton = (label, ico, onclick, attrs) =>
  el("button", {class: "ui-button ui-icon-button", type: "button", "data-variant": "quiet", "aria-label": label, title: label, onclick, ...attrs}, icon(ico));

export class HTTPError extends Error {
  constructor(status, body) { super(body?.message || body?.error?.message || (status === 404 ? "Not found" : "The node answered with an error (" + status + ").")); this.status = status; this.code = body?.code || body?.error?.code || ""; }
}
export async function api(path, body) {
  let r;
  try {
    r = await fetch(path, body === undefined ? {credentials} : {method: "POST", credentials, headers: {"Content-Type": "application/json"}, body: JSON.stringify(body)});
  } catch { throw new Error("This node can't be reached right now."); }
  if (!r.ok) throw new HTTPError(r.status, await r.json().catch(() => null));
  return r.status === 204 ? null : r.json();
}

export function dur(s) {
  s = Math.max(0, Math.floor(s || 0));
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), x = String(s % 60).padStart(2, "0");
  return h ? `${h}:${String(m).padStart(2, "0")}:${x}` : `${m}:${x}`;
}
export function spoken(s) { // for screen readers
  s = Math.floor(s || 0);
  const p = (n, w) => (n ? `${n} ${w}${n === 1 ? "" : "s"}` : "");
  return [p(Math.floor(s / 3600), "hour"), p(Math.floor((s % 3600) / 60), "minute"), p(s % 60, "second")].filter(Boolean).join(" ") || "0 seconds";
}
export function when(t) {
  const d = new Date(t);
  return isNaN(d) ? "" : d.toLocaleDateString(undefined, {year: "numeric", month: "short", day: "numeric"});
}
const rel = new Intl.RelativeTimeFormat(undefined, {numeric: "auto"});
export function ago(t) {
  const s = (new Date(t) - Date.now()) / 1000;
  if (isNaN(s)) return "";
  for (const [n, u] of [[31536000, "year"], [2592000, "month"], [604800, "week"], [86400, "day"], [3600, "hour"], [60, "minute"]])
    if (Math.abs(s) >= n) return rel.format(Math.trunc(s / n), u);
  return "just now";
}
export const count = (n) => new Intl.NumberFormat(undefined, {notation: "compact", maximumFractionDigits: 1}).format(n || 0);
export const plural = (n, w, many) => `${count(n)} ${n === 1 ? w : many || w + "s"}`;
export function bytes(n) {
  n = Number(n || 0);
  if (n < 1000) return n + " B";
  const u = ["kB", "MB", "GB", "TB"];
  let i = -1;
  do { n /= 1000; i++; } while (n >= 1000 && i < u.length - 1);
  return n.toFixed(n < 10 ? 1 : 0) + " " + u[i];
}

export const channelID = (x) => typeof x === "string" && /^rt1[a-z2-7]{52}$/.test(x);
export const videoID = (x) => typeof x === "string" && /^[a-z2-7]{16}$/.test(x);
export const okBase = (u) => typeof u === "string" && /^https?:\/\/[^\s/"'<>\\@]+$/.test(u);
export const cleanBase = (u) => { const b = String(u || "").replace(/\/+$/, ""); return okBase(b) ? b : ""; };
export const mediaURL = (base, ch, vid, file) => `${base || ""}/c/${encodeURIComponent(ch)}/v/${encodeURIComponent(vid)}/${String(file).split("/").map(encodeURIComponent).join("/")}`;
export const watchPath = (ch, vid) => `/w/${ch}/${vid}`;

export const LABELS = {
  animation: "Animation", art: "Art", autos: "Cars", comedy: "Comedy", education: "Education", film: "Film", food: "Food", gaming: "Gaming", howto: "How to",
  music: "Music", nature: "Nature", news: "News", people: "People", science: "Science and tech", sports: "Sports", talks: "Talks", travel: "Travel", other: "Other",
};
export const LICENCES = {
  reserved: "All rights reserved", "cc-by": "Creative Commons: credit the creator", "cc-by-sa": "Creative Commons: credit, share alike",
  "cc-by-nd": "Creative Commons: credit, no changes", "cc-by-nc": "Creative Commons: credit, not for sale", "cc-by-nc-sa": "Creative Commons: credit, not for sale, share alike",
  "cc-by-nc-nd": "Creative Commons: credit, not for sale, no changes", cc0: "Public domain (CC0)",
};
export const REASONS = {
  violence: "Violent or repulsive", sexual: "Sexual", hateful: "Hateful or abusive", dangerous: "Harmful or dangerous", "child-safety": "Harms children",
  spam: "Spam or misleading", copyright: "Uses someone's work without permission", privacy: "Breaks someone's privacy", other: "Something else",
};
export function langName(code) {
  try { return new Intl.DisplayNames(undefined, {type: "language"}).of(code) || code; } catch { return code; }
}

export const say = (text, o) => toast(text, o);
export const fail = (e) => toast(e?.message || String(e), {tone: "danger"});
export async function copy(text, done = "Copied.") {
  try { await navigator.clipboard.writeText(text); say(done); return true; } catch { /* no permission, or an insecure page */ }
  const t = el("textarea", {class: "ui-visually-hidden", value: text, "aria-hidden": "true"});
  (document.querySelector("dialog[open]") || document.body).append(t);
  t.select();
  const ok = document.execCommand("copy");
  t.remove();
  say(ok ? done : "Select the text and copy it.");
  return ok;
}

// linked turns web addresses, #tags and times in plain text into links; everything else stays text.
export function linked(text, {onTime, duration} = {}) {
  const out = [], re = /(https?:\/\/[^\s<>"']+)|(?:^|(?<=\s))#([\p{L}\p{N}_-]{1,40})|(?<![\d:])((?:\d{1,2}:)?\d{1,2}:\d{2})(?![\d:])/gu;
  let last = 0;
  for (const m of String(text).matchAll(re)) {
    let len = m[0].length, node = null;
    if (m[1]) {
      const u = m[1].replace(/[.,;:!?)\]]+$/, "");
      len = u.length;
      node = el("a", {href: u, rel: "noopener noreferrer nofollow", target: "_blank", text: u});
    } else if (m[2]) node = el("a", {href: "/search?tag=" + encodeURIComponent(m[2].toLowerCase()), text: "#" + m[2]});
    else if (onTime) {
      const t = m[3].split(":").reduce((a, x) => a * 60 + Number(x), 0);
      if (!duration || t < duration) node = el("button", {type: "button", class: "linklike", text: m[3], "aria-label": "Go to " + spoken(t), onclick: () => onTime(t)});
    }
    if (!node) continue;
    out.push(text.slice(last, m.index), node);
    last = m.index + len;
  }
  out.push(text.slice(last));
  return out;
}

// dialog makes a kit dialog (a sheet on phones), opens it, and removes it when it closes.
export function dialog(title, body, {actions = [], wide, onclose, guard} = {}) {
  const id = "d" + Math.random().toString(36).slice(2, 8);
  const d = el("dialog", {class: "ui-dialog", "aria-labelledby": id, "data-ui-compact-sheet": true, "data-size": wide && "wide"},
    el("div", {class: "ui-dialog-header"}, el("h2", {id, text: title}), iconButton("Close", "close", () => d.close())),
    el("div", {class: "ui-dialog-body"}, body), actions.length ? el("div", {class: "ui-dialog-footer"}, actions) : null);
  const back = document.activeElement;
  d.addEventListener("click", (e) => { if (e.target === d && !guard) { const r = d.getBoundingClientRect(); if (e.clientY < r.top || e.clientY > r.bottom || e.clientX < r.left || e.clientX > r.right) d.close(); } });
  d.addEventListener("close", () => { d.remove(); onclose?.(); if (back?.isConnected) back.focus({preventScroll: true}); }, {once: true});
  // In full screen only what is inside the full-screen element shows.
  (document.fullscreenElement || document.body).append(d);
  d.showModal();
  return d;
}

export function saveFile(name, data, type = "application/json") {
  const url = URL.createObjectURL(new Blob([data], {type}));
  const a = el("a", {href: url, download: name});
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 10000);
}
