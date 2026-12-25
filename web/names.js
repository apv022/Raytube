// The name a visitor picks for this node's chats and comments: a handle and a token kept in this
// browser. It is not an account and not a Sol identity.
import {api, HTTPError, credentials, el, fail, dialog, button} from "./lib.js";
import {pow} from "./hash.js";

const key = "raytube.chat." + location.host;
export const me = () => { try { return JSON.parse(localStorage.getItem(key) || "null"); } catch { return null; } };
export const forget = () => localStorage.removeItem(key);
export const NAME = /^[a-z0-9_]{3,24}$/;

export async function solve() {
  const c = await api("/chat/challenge");
  return {challenge: c.challenge, solution: await pow(c.challenge, c.bits)};
}
export async function register(handle, guest = false) {
  handle = handle.trim().toLowerCase();
  if (!guest && !NAME.test(handle)) throw new Error("Pick a name of 3 to 24 lowercase letters, digits or _.");
  const j = await api("/chat/register", {handle: guest ? "" : handle, guest, ...(await solve())});
  localStorage.setItem(key, JSON.stringify(j));
  return j;
}
// send posts as this visitor, asking for a name first when there is none.
export async function send(path, body) {
  for (let i = 0; i < 2; i++) {
    const who = me()?.guest ? null : me();
    const id = who || (await ask());
    if (!id) return null;
    try { return (await api(path, {token: id.token, ...body})) || true; } catch (e) {
      if (!(e instanceof HTTPError) || e.code !== "no_identity" || i) throw e;
      forget(); // the node no longer knows this name
    }
  }
}
export function ask() {
  return new Promise((done) => {
    let who = null;
    const name = el("input", {class: "ui-input", maxlength: 24, autocomplete: "nickname", autocapitalize: "none", spellcheck: "false", id: "pick-name", required: true});
    const go = button("Use this name", null, {variant: "primary", attrs: {type: "submit", form: "pick-form"}});
    const d = dialog("Pick a name", el("form", {id: "pick-form", class: "ui-stack", "data-gap": "sm", onsubmit: async (e) => {
      e.preventDefault();
      go.setAttribute("aria-busy", "true");
      go.disabled = true;
      try { who = await register(name.value); d.close(); } catch (err) { fail(err); }
      go.disabled = false;
      go.removeAttribute("aria-busy");
    }}, el("div", {class: "ui-field"}, el("label", {class: "ui-label", for: "pick-name", text: "Name"}), name, el("p", {class: "ui-hint", text: "Lowercase letters, digits or _. It is for this node's comments and chats only: no account, no e-mail. It stays in this browser."}))), {actions: [go], onclose: () => done(who)});
    name.focus();
  });
}
export {credentials};
