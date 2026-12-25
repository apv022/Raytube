// What the Studio's pages share: calling actions, form pieces, and the few lists they all need.
import {el, add, icon, button, iconButton, dialog, bytes, dur, when, ago, plural, say, fail, copy, saveFile, LABELS, LICENCES, REASONS, langName} from "../web/lib.js";
import {confirm as ask} from "../ui/js/dialog.js";
export {el, add, icon, button, iconButton, dialog, bytes, dur, when, ago, plural, say, fail, copy, saveFile, LABELS, LICENCES, REASONS, langName};

// act calls one of RayTube's declared Sol actions, as this page.
export async function act(name, args = {}) {
  return req("/api/studio-action/raytube." + name, {method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(args)});
}
export async function req(path, opts = {}) {
  let r;
  try { r = await fetch(path, {credentials: "same-origin", ...opts}); } catch { throw new Error("RayTube isn't answering. Is it still running?"); }
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw Object.assign(new Error(j.error?.message || j.message || r.statusText || "That didn't work."), {status: r.status, body: j});
  return j;
}

export const S = {settings: {}, channels: [], status: {}, reports: 0, held: 0};
export async function refresh() { [S.settings, S.channels] = await Promise.all([act("settings"), act("channels")]); }
export const channelOf = (id) => S.channels.find((c) => c.id === id);
export const publicBase = () => (S.settings.public_url || "").replace(/\/+$/, "");
export const go = (h) => dispatchEvent(new CustomEvent("studio:go", {detail: h}));

export const confirm = (title, body, confirmLabel, tone = "danger") => ask({title, body, confirmLabel, tone});
// working runs f with the button busy, and reports what goes wrong.
export const working = (f) => async (e) => {
  const b = e.currentTarget?.tagName === "FORM" ? e.submitter : e.currentTarget;
  e.preventDefault?.();
  if (b) { if (b.disabled) return; b.disabled = true; b.setAttribute("aria-busy", "true"); }
  try { await f(e); } catch (err) { fail(err); }
  if (b) { b.disabled = false; b.removeAttribute("aria-busy"); }
};

let n = 0;
export function field(label, input, hint) {
  const c = input.matches("input,textarea,select") ? input : input.querySelector("input,textarea,select");
  c.id ||= "f" + ++n;
  if (hint) c.setAttribute("aria-describedby", c.id + "h");
  return el("div", {class: "ui-field"}, el("label", {class: "ui-label", for: c.id, text: label}), input, hint ? el("p", {class: "ui-hint", id: c.id + "h", text: hint}) : null);
}
export const text = (value, attrs) => el("input", {class: "ui-input", type: "text", value: value ?? "", ...attrs});
export function area(value, attrs) { const t = el("textarea", {class: "ui-textarea", rows: 5, ...attrs}); t.value = value ?? ""; return t; }
export function select(options, value, attrs) {
  const s = el("select", {class: "ui-select", ...attrs}, options.map(([v, t]) => el("option", {value: v, text: t})));
  s.value = value ?? options[0]?.[0] ?? "";
  return s;
}
export const check = (label, on, hint, attrs) => { const c = el("input", {type: "checkbox", checked: on, ...attrs}); const l = el("label", {class: "ui-check"}, c, el("span", {}, label, hint ? el("span", {class: "ui-hint", text: hint}) : null)); l.input = c; return l; };
export const file = (accept, attrs) => el("input", {class: "ui-input", type: "file", accept, ...attrs});
export function toggleRow(title, desc, on, onchange) {
  const i = el("input", {class: "ui-switch", type: "checkbox", role: "switch", checked: on});
  i.addEventListener("change", async () => { i.disabled = true; try { await onchange(i.checked); } catch (e) { i.checked = !i.checked; fail(e); } i.disabled = false; });
  return el("label", {class: "ui-setting"}, el("span", {class: "ui-setting-text"}, el("span", {class: "ui-setting-title", text: title}), desc ? el("span", {class: "ui-setting-desc", text: desc}) : null), i);
}
export const row = (title, desc, value, on) => el(typeof on === "string" ? "a" : on ? "button" : "div", {class: "ui-setting", type: typeof on === "function" ? "button" : null, href: typeof on === "string" ? on : null, "data-chevron": !!on, onclick: typeof on === "function" ? on : null},
  el("span", {class: "ui-setting-text"}, el("span", {class: "ui-setting-title", text: title}), desc ? el("span", {class: "ui-setting-desc", text: desc}) : null), value != null ? el("span", {class: "ui-setting-value"}, value) : null);
export const group = (title, ...rows) => el("section", {class: "ui-settings"}, title ? el("h2", {class: "ui-settings-title", text: title}) : null, el("div", {class: "ui-settings-group"}, rows));
export const head = (title, ...end) => el("div", {class: "page-head"}, el("h1", {text: title}), end.length ? el("div", {class: "ui-actions"}, end) : null);
export const card = (title, ...kids) => el("section", {class: "ui-card ui-stack", "data-gap": "sm"}, title ? el("h2", {text: title}) : null, kids);
export const status = (tone, t) => el("span", {class: "ui-status", "data-tone": tone, text: t});
export const note = (tone, ...kids) => el("div", {class: "ui-alert", "data-tone": tone}, icon({warning: "warning", danger: "error", success: "success"}[tone] || "info"), el("div", {}, kids));
export const empty = (ico, title, t, ...actions) => el("div", {class: "ui-empty"}, icon(ico), el("h2", {text: title}), t ? el("p", {text: t}) : null, actions.length ? el("div", {class: "ui-actions"}, actions) : null);
export const linkButton = (t, href, {variant, ico, ...a} = {}) => el("a", {class: "ui-button", "data-variant": variant, href, ...a}, ico && icon(ico), t);

export const localTime = (t) => { if (!t) return ""; const d = new Date(t); d.setMinutes(d.getMinutes() - d.getTimezoneOffset()); return d.toISOString().slice(0, 16); };
export const fromLocal = (v) => (v ? new Date(v).toISOString() : null);
export const stamp = (t) => (t ? new Date(t).toLocaleString(undefined, {dateStyle: "medium", timeStyle: "short"}) : "");
export const VIS = [["public", "Public"], ["unlisted", "Unlisted: anyone with the link"], ["private", "Private: only your devices"]];
export const POLICY = [["registered", "Anyone with a name on this node"], ["held", "I approve each one first"], ["off", "Off"]];
export const LANGS = "en es fr de pt it nl pl uk ru ar he fa hi bn pa ur ta te zh ja ko vi th id ms tl tr sv no da fi cs sk hu ro el bg hr sr sw am yo ha zu".split(" ");
export const langOptions = (now, none = "Not said") => [["", none], ...[...new Set([...LANGS, now].filter(Boolean))].map((c) => [c, langName(c)]).sort((a, b) => a[1].localeCompare(b[1]))];

// bars draws daily numbers as a small column chart with the numbers readable as text.
export function bars(days, {n = 28, label, format = String}) {
  const list = [];
  for (let i = n - 1; i >= 0; i--) { const d = new Date(Date.now() - i * 864e5).toISOString().slice(0, 10); list.push([d, days?.[d] || 0]); }
  const top = Math.max(1, ...list.map(([, v]) => v)), total = list.reduce((a, [, v]) => a + v, 0);
  const cols = list.map(([d, v]) => { const i = el("i", {title: `${when(d + "T12:00:00Z")}: ${format(v)}`, "data-zero": !v}); i.style.setProperty("--h", (v / top) * 100 + "%"); return i; });
  return el("figure", {class: "bars-box"}, el("figcaption", {}, el("strong", {text: format(total)}), " ", el("span", {class: "ui-muted", text: `${label}, last ${n} days`})), el("div", {class: "bars", role: "img", "aria-label": `${format(total)} ${label} in the last ${n} days. Highest day: ${format(top === 1 && !total ? 0 : top)}.`}, cols));
}
// channelPick is a select of the creator's channels, remembered for the next form.
export function channelPick() {
  const last = localStorage.getItem("raytube:studio:channel");
  const s = select(S.channels.map((c) => [c.id, c.name]), channelOf(last) ? last : S.channels[0]?.id, {onchange: () => localStorage.setItem("raytube:studio:channel", s.value)});
  return s;
}
export const needChannel = () => empty("user", "Make your channel first", "A channel is a name and a key that stays on this computer. You need one to publish.", linkButton("Make a channel", "#/channels", {variant: "primary"}));
export const thumbOf = (v) => el("span", {class: "thumb"}, v.status === "ready" ? el("img", {src: `/preview/${v.id}/thumb.jpg?${(v.manifest_sha256 || "").slice(0, 8)}`, alt: "", loading: "lazy", onerror: (e) => e.target.remove()}) : icon("video"), v.duration ? el("span", {class: "badge", text: dur(v.duration)}) : null);
