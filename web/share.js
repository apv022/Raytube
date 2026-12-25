// Sharing and reporting.
import {el, button, copy, dur, dialog, say, fail, api, REASONS, inSol, cleanBase} from "./lib.js";
import {shareURL} from "./cards.js";
import {node} from "./data.js";
import {solve} from "./names.js";
import {qr} from "./qr.js";

// o: {title, path, base, time: seconds or null, embed: path, note}
export function shareDialog(o) {
  const url = shareURL(o.path, cleanBase(o.base));
  if (!url) {
    return dialog("Share", [el("p", {text: "Your node has no public address yet, so other people can't open a link to it."}), el("div", {class: "ui-actions"}, el("a", {class: "ui-button", "data-variant": "primary", href: "/studio#/settings", text: "Set up a public address"}))]);
  }
  let link = url;
  const field = el("input", {class: "ui-input", readonly: true, value: link, "aria-label": "Link", onfocus: (e) => e.target.select()});
  const code = el("div", {class: "qr-box"});
  const draw = () => { field.value = link; const q = qr(link); code.replaceChildren(...(q ? [q] : [el("p", {class: "ui-muted", text: "This link is too long for a QR code."})])); };
  draw();
  const at = o.time > 1 ? el("label", {class: "ui-check"}, el("input", {type: "checkbox", onchange: (e) => { link = url + (e.target.checked ? "?t=" + Math.floor(o.time) : ""); draw(); }}), el("span", {text: "Start at " + dur(o.time)})) : null;
  const embed = o.embed && node?.embeds !== false ? `<iframe src="${shareURL(o.embed, cleanBase(o.base))}" width="640" height="360" title="${o.title.replace(/[&"<>]/g, (c) => ({"&": "&amp;", '"': "&quot;", "<": "&lt;", ">": "&gt;"})[c])}" allow="fullscreen; picture-in-picture" allowfullscreen></iframe>` : "";
  const onion = /\.onion(:|\/|$)/.test(url.replace(/^https?:\/\//, "")), local = /^https?:\/\/(localhost|127\.|\[::1\]|10\.|192\.168\.)/.test(url);
  dialog("Share", [el("div", {class: "ui-input-group"}, field, button("Copy", () => copy(link, "Link copied."), {variant: "primary"})), at,
    o.note ? el("p", {class: "ui-hint", text: o.note}) : null, el("p", {class: "ui-hint", text: local ? "This address only works on this computer or its local network." : onion ? "Works without an account. A .onion address opens in Tor Browser." : "Works in any browser, without an account."}),
    el("div", {class: "ui-actions"}, navigator.share ? button("Send to an app", () => navigator.share({title: o.title, url: link}).catch(() => {}), {ico: "send"}) : null,
      embed ? button("Copy embed code", () => copy(embed, "Embed code copied. Paste it into a web page."), {ico: "code"}) : null), code]);
}

export function reportDialog({kind, channel, video, title}) {
  const reason = el("div", {class: "ui-stack", "data-gap": "xs", role: "radiogroup", "aria-label": "What is wrong?"}, Object.entries(REASONS).map(([v, t]) => el("label", {class: "ui-check"}, el("input", {type: "radio", name: "reason", value: v}), el("span", {text: t}))));
  const note = el("textarea", {class: "ui-textarea", maxlength: 1000, rows: 3, id: "report-note"});
  const go = button("Send report", async () => {
    const r = reason.querySelector(":checked")?.value;
    if (!r) return say("Pick what is wrong.", {tone: "danger"});
    go.disabled = true;
    go.setAttribute("aria-busy", "true");
    try { await api("/report", {kind, channel, video, reason: r, note: note.value.trim(), ...(await solve())}); d.close(); say("Report sent to the person who runs this node."); } catch (e) { fail(e); }
    go.disabled = false;
    go.removeAttribute("aria-busy");
  }, {variant: "primary"});
  const d = dialog("Report " + (kind === "video" ? "this video" : "this channel"), [el("p", {class: "ui-muted", text: `“${title}”. The report goes to the person who runs ${node?.node?.name || "this node"}. They see what you write, not who you are.`}), reason, el("div", {class: "ui-field"}, el("label", {class: "ui-label", for: "report-note", text: "Anything to add? (optional)"}), note)], {actions: [go]});
}
