// The live page: the stream, its state, and the chat beside it.
import {el, icon, api, button, iconButton, say, fail, credentials, inSol, linked} from "./lib.js";
import * as lib from "./library.js";
import {avatar, followButton} from "./cards.js";
import {getNode, node} from "./data.js";
import {Player} from "./player.js";
import {shareDialog} from "./share.js";
import {send, me, register} from "./names.js";
import {choose} from "../ui/js/choice.js";

const STATE = {scheduled: "Upcoming", live: "Live", reconnecting: "Reconnecting", ended: "Ended", off: "Offline"};

export async function live([ch, sid], _, ctx) {
  const [d] = await Promise.all([api(`/api/live/${ch}/${sid}`), getNode()]);
  const RT = window.RT, p = d.profile || {name: ch, handle: ""};
  const badge = el("span", {class: "ui-badge state"}), note = el("p", {class: "ui-muted", role: "status"});
  const player = new Player({live: true, title: d.title, artist: p.name, RT, autostart: true});
  player.video.muted = true; // browsers only start sound after a tap
  const unmute = button("Tap for sound", () => { player.video.muted = false; unmute.remove(); }, {ico: "mute", size: "sm", attrs: {class: "ui-button p-unmute"}});
  player.root.append(unmute);
  player.video.addEventListener("volumechange", () => { if (!player.video.muted) unmute.remove(); });
  RT.player = player;
  RT.video = player.video;
  const chat = chatPanel(ch, sid, d.chat);
  const page = el("div", {class: "watch live", "data-chat": !!chat}, el("div", {class: "stage"}, player.root), el("div", {class: "below"}, el("h1", {}, d.title, " ", badge), note,
    el("div", {class: "w-row"}, el("div", {class: "w-who"}, el("a", {class: "w-ch", href: "/c/" + ch}, avatar(ch, p.name, !!p.avatar, "", "sm"), el("span", {}, el("strong", {text: p.name}), el("span", {class: "ui-muted", text: "@" + p.handle}))), followButton({id: ch, name: p.name, handle: p.handle, base: "", avatar: !!p.avatar})),
      el("div", {class: "w-act"}, button("Share", () => shareDialog({title: d.title, path: `/l/${ch}/${sid}`}), {variant: "outline", ico: "share"}))),
    el("p", {class: "ui-hint", text: "A livestream comes straight from the creator's own connection and isn't mirrored, so it can drop when many people watch."})), chat ? el("aside", {class: "side"}, chat.node) : null);
  let state = "", lag = 0;
  const src = `/live/${ch}/${sid}/index.m3u8`;
  const set = (s, x) => {
    const was = state;
    state = RT.state = s;
    badge.textContent = STATE[s] || s;
    badge.dataset.state = s;
    if (s === "live") { player.say(""); note.textContent = ""; if (was !== "live") player.setLive(src); }
    else if (s === "reconnecting") player.say("The creator's connection dropped. Waiting for it to come back…");
    else if (s === "scheduled") { const t = d.scheduled && new Date(d.scheduled); player.say(t ? "Starts " + t.toLocaleString(undefined, {dateStyle: "medium", timeStyle: "short"}) : "Starting soon. This page starts playing by itself."); }
    else if (s === "ended" || s === "off") {
      player.stopLive();
      unmute.remove();
      const id = x?.replay_video;
      RT.replay = id;
      player.say(s === "off" ? "The creator is offline." : "The stream has ended.", id ? el("a", {class: "ui-button replay", "data-variant": "primary", href: `/w/${ch}/${id}`, text: "Watch the replay"}) : null);
      if (s === "ended" && d.replay && !id) note.textContent = "A replay will show here once it's ready.";
    }
  };
  set(d.state, d);
  lag = setInterval(() => { const l = player.hls?.latency; if (l > 0) { RT.latency = l; if (state === "live") note.textContent = `About ${Math.round(l)} seconds behind the camera.`; } }, 1000);
  // State and chat share one event stream. The browser reconnects it by itself and carries on
  // after the last message it saw.
  const es = new EventSource(`/chat/${ch}/${sid}/events`);
  es.addEventListener("state", (e) => { const s = JSON.parse(e.data); if (s.state && (s.state !== state || (s.state === "ended" && s.replay_video))) set(s.state, s); chat?.mode(s.chat); });
  es.addEventListener("message", (e) => chat?.add(JSON.parse(e.data)));
  es.addEventListener("delete", (e) => chat?.add(JSON.parse(e.data)));
  es.onerror = () => chat?.online(false);
  es.onopen = () => chat?.online(true);
  return {title: d.title, node: page, wide: true, destroy: () => { es.close(); clearInterval(lag); player.destroy(); }};
}

function chatPanel(ch, sid, cfg) {
  if (!cfg || cfg.mode === "off") return null;
  const log = el("ol", {class: "msgs", role: "log", "aria-live": "polite", tabindex: "0", "aria-label": "Chat messages"});
  const note = el("p", {class: "ui-hint", role: "status"}), jump = button("New messages", () => { log.scrollTop = log.scrollHeight; }, {size: "sm", ico: "arrow-start", attrs: {class: "ui-button jump", hidden: true}});
  const text = el("input", {class: "ui-input", maxlength: 300, placeholder: "Say something", "aria-label": "Chat message", autocomplete: "off", enterkeyhint: "send"});
  const go = el("button", {class: "ui-button ui-icon-button", type: "submit", "aria-label": "Send", "data-variant": "primary"}, icon("send"));
  const form = el("form", {class: "chat-form", onsubmit: async (e) => {
    e.preventDefault();
    if (!text.value.trim()) return;
    go.disabled = true;
    try {
      if (cfg.mode === "guest" && !me()) { note.textContent = "Checking you're not a robot…"; await register("", true); }
      const who = me();
      if (cfg.mode === "guest" && who?.guest) await api(`/chat/${ch}/${sid}/messages`, {token: who.token, text: text.value});
      else if (!(await send(`/chat/${ch}/${sid}/messages`, {text: text.value}))) return;
      text.value = "";
    } catch (err) { sys(err.message); } finally { go.disabled = false; draw(); }
  }}, text, go);
  const rows = new Map();
  const bottom = () => log.scrollHeight - log.scrollTop - log.clientHeight < 40;
  const push = (n) => { const stick = bottom(); log.append(n); while (log.children.length > 300) { const f = log.firstChild; for (const [k, v] of rows) if (v === f) { rows.delete(k); break; } f.remove(); } if (stick) log.scrollTop = log.scrollHeight; else jump.hidden = false; };
  log.addEventListener("scroll", () => { if (bottom()) jump.hidden = true; }, {passive: true});
  const sys = (t) => push(el("li", {class: "msg sys", text: t}));
  const add = (m) => {
    if (m.deletes) { rows.get(m.deletes)?.remove(); rows.delete(m.deletes); return; }
    if (rows.has(m.seq)) return;
    const own = m.role === "creator" || m.role === "moderator";
    const n = el("li", {class: "msg", "data-role": m.role}, el("b", {text: m.handle || ""}), own ? el("span", {class: "ui-badge", text: m.role === "creator" ? "Creator" : "Moderator"}) : null, " ", el("span", {text: m.text}),
      own ? null : iconButton("Report this message", "flag", async (e) => { const v = await choose(e.currentTarget, {title: "Report this message", options: [{value: "spam", label: "Spam"}, {value: "hateful", label: "Hateful or abusive"}, {value: "other", label: "Something else"}]}); if (v) try { if (await send(`/chat/${ch}/${sid}/report`, {seq: m.seq, reason: v})) say("Reported to the creator."); } catch (err) { fail(err); } }));
    rows.set(m.seq, n);
    push(n);
  };
  let on = true;
  const draw = () => {
    const can = ["registered", "approved", "guest"].includes(cfg.mode), who = me();
    form.hidden = !can;
    note.textContent = !on ? "Reconnecting to the chat…" : !can ? "Only the creator and moderators write here." : [who && !who.guest ? `You're ${who.handle}.` : cfg.mode === "guest" ? "You're writing as a guest." : "You pick a name when you send your first message.", cfg.mode === "approved" && "The creator approves who can write.", cfg.slow_seconds > 0 && `Slow mode: one message every ${cfg.slow_seconds} s.`].filter(Boolean).join(" ");
  };
  draw();
  return {node: el("section", {class: "ui-card chat", "aria-label": "Live chat"}, el("h2", {text: "Live chat"}), log, jump, form, note), add, mode: (c) => { if (c) { cfg = {...cfg, ...c}; draw(); } }, online: (x) => { on = x; draw(); }};
}
