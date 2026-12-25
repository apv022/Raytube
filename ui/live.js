// Live: going live, the control room and its chat.
import {el, act, S, icon, button, iconButton, dialog, say, fail, copy, go, head, card, empty, field, text, select, check, status, note, confirm, working, channelOf, channelPick, needChannel, publicBase, linkButton, bytes, dur, stamp, localTime, fromLocal, row, group} from "./common.js";
import {loadHls} from "../web/player.js";
import {choose} from "../ui/js/choice.js";

const CHAT = [["registered", "Anyone with a name on this node"], ["guest", "Guests too, without a name"], ["approved", "Only people I approve"], ["read_only", "Only me and my moderators"], ["off", "No chat"]];
const STATE = {scheduled: ["neutral", "Not started"], live: ["danger", "Live"], reconnecting: ["warning", "Encoder dropped"], ended: ["neutral", "Ended"], off: ["neutral", "Offline"]};
const liveURL = (s) => (publicBase() ? `${publicBase()}/l/${s.channel}/${s.id}` : "");

export async function live() {
  if (!S.channels.length) return {node: [head("Live"), needChannel()]};
  const st = await act("status"), l = st.live || {}, box = el("div", {class: "ui-stack", "data-gap": "lg"});
  const draw = async () => {
    const ss = await act("streams"), now = ss.filter((s) => s.state !== "ended"), old = ss.filter((s) => s.state === "ended");
    const item = (s) => el("li", {class: "ui-media-row", "data-stream": s.id}, el("a", {class: "ui-media-main", href: "#/live/" + s.id}, el("span", {class: "ui-media-text"}, el("span", {class: "ui-media-title", text: s.title}), el("span", {class: "ui-media-sub"}, status(...STATE[s.state]), " " + [s.visibility === "unlisted" ? "Unlisted" : "", s.state === "scheduled" && s.scheduled ? "for " + stamp(s.scheduled) : "", s.ended ? stamp(s.ended) : "", s.replay_video ? "Replay saved" : ""].filter(Boolean).join(" · ")))), icon("chevron-end"));
    box.replaceChildren(...[now.length ? el("ul", {class: "ui-media-list"}, now.map(item)) : null, old.length ? el("section", {class: "ui-stack"}, el("h2", {text: "Earlier"}), el("ul", {class: "ui-media-list"}, old.map(item))) : null, !ss.length ? empty("live", "Nothing planned", "Make a stream, then send it from OBS or any app that speaks RTMP.") : null].filter(Boolean));
  };
  await draw();
  const off = !S.settings.live_ingest;
  return {node: [head("Live", off ? null : button("New stream", newStream, {variant: "primary", ico: "plus"})),
    off ? setup() : l.running ? null : note("warning", el("p", {text: l.error || "The live server isn't running."}), button("Try again", working(async () => { await act("settings.update", {live_ingest: false}); S.settings = await act("settings.update", {live_ingest: true}); go("#/live"); }), {size: "sm"})), box,
    off ? null : el("p", {class: "ui-hint"}, `Listening for your encoder on rtmp://${l.rtmp || S.settings.rtmp_listen}. `, el("button", {class: "linklike", type: "button", text: "Turn live off", onclick: async () => { if (await confirm("Turn live off?", "A stream that is running now ends.", "Turn off")) { try { S.settings = await act("settings.update", {live_ingest: false}); go("#/live"); } catch (e) { fail(e); } } }}))], refresh: draw, on: ["stream"]};
}
function setup() {
  const addr = text(S.settings.rtmp_listen || "127.0.0.1:1935"), where = select([["127.0.0.1", "On this computer"], ["0.0.0.0", "On another device in my network"]], (S.settings.rtmp_listen || "").startsWith("0.0.0.0") ? "0.0.0.0" : "127.0.0.1", {onchange: () => { addr.value = where.value + ":" + (addr.value.split(":").pop() || "1935"); }});
  return card("Set up live", el("p", {text: "RayTube takes the picture from OBS or another streaming app, and shows it to viewers about 10 seconds later. It needs the free program mediamtx on this computer."}), el("p", {class: "ui-muted", text: "A livestream goes from your connection to every viewer at once and can't be mirrored. At 720p each viewer takes about 3 Mb/s of your upload speed."}),
    el("form", {class: "ui-form narrow", onsubmit: working(async () => { S.settings = await act("settings.update", {live_ingest: true, rtmp_listen: addr.value.trim()}); say("Live is ready."); go("#/live"); })}, field("Where is your streaming app?", where), field("Address for the encoder", addr, "Anyone who can reach this address still needs a stream key."), el("div", {class: "ui-actions"}, button("Turn on live", null, {variant: "primary", attrs: {type: "submit"}}))));
}
function form(s = {}) {
  const c = s.chat || {mode: "registered", slow_seconds: 2, retention_days: 30};
  const f = {title: text(s.title, {maxlength: 120, required: true, placeholder: "What are you streaming?"}), ch: channelPick(), vis: select([["public", "Public"], ["unlisted", "Unlisted: anyone with the link"]], s.visibility), at: el("input", {class: "ui-input", type: "datetime-local", value: localTime(s.scheduled)}), replay: check("Save a replay when it ends", s.replay ?? true, "It becomes a normal video, which mirrors can keep."),
    chat: select(CHAT.filter(([k]) => k !== "guest" || S.settings.guest_chat || c.mode === "guest"), c.mode), slow: select([0, 2, 5, 10, 30, 60, 300].map((n) => [n, n ? `One message every ${n} seconds` : "No limit"]), c.slow_seconds), keep: select([1, 7, 30, 90, 365].map((n) => [n, n === 1 ? "1 day" : `${n} days`]), c.retention_days || 30)};
  return {f, nodes: [field("Title", f.title), !s.id && S.channels.length > 1 ? field("Channel", f.ch) : null, field("Who can see it", f.vis), field("Starts (optional)", f.at, "Shown to viewers. You start by sending from your encoder."), field("Who can chat", f.chat), field("Slow mode", f.slow), field("Keep the chat for", f.keep), f.replay],
    args: () => ({title: f.title.value.trim(), visibility: f.vis.value, scheduled: fromLocal(f.at.value), replay: f.replay.input.checked, chat: {...c, mode: f.chat.value, slow_seconds: Number(f.slow.value), retention_days: Number(f.keep.value)}})};
}
function newStream() {
  const x = form();
  const b = button("Make stream", null, {variant: "primary", attrs: {type: "submit", form: "new-stream"}});
  const d = dialog("New stream", el("form", {id: "new-stream", class: "ui-form", onsubmit: async (e) => {
    e.preventDefault();
    b.disabled = true;
    try { const a = x.args(); if (!a.scheduled) delete a.scheduled; const out = await act("stream.create", {channel: x.f.ch.value, ...a}); d.close(); go("#/live/" + out.stream.id); keyDialog(out); } catch (err) { fail(err); }
    b.disabled = false;
  }}, x.nodes), {actions: [b]});
}
function keyDialog(out) {
  const line = (t, v) => el("div", {class: "ui-field"}, el("span", {class: "ui-label", text: t}), el("div", {class: "ui-input-group"}, text(v, {readonly: true, "aria-label": t, class: "ui-input mono", onfocus: (e) => e.target.select()}), button("Copy", () => copy(v))));
  dialog("Connect your encoder", [el("p", {text: "In OBS open Settings, Stream, choose Custom, and paste these two:"}), line("Server", out.server), line("Stream key", out.stream_key), note("warning", el("p", {text: "The key is shown only now. Anyone who has it can stream as you, so don't show it on screen. You can make a new one at any time."})), el("p", {class: "ui-hint", text: "In OBS set the keyframe interval to 2 seconds. Then press Start streaming there."})], {guard: true});
}

export async function stream([id]) {
  let s = (await act("streams")).find((x) => x.id === id);
  if (!s) return {node: empty("live", "That stream is gone", "", linkButton("Live", "#/live"))};
  const top = el("div", {class: "ui-stack"}), health = el("dl", {class: "ui-dl"}), video = el("video", {class: "preview", controls: true, muted: true, playsinline: true}), stage = el("div", {class: "stage-box"});
  let hls = null;
  const play = async () => {
    if (hls || s.state !== "live") return;
    const Hls = await loadHls();
    if (!Hls?.isSupported()) { video.src = `/preview-live/${s.id}/index.m3u8`; return; }
    hls = new Hls({liveSyncDurationCount: 3});
    hls.on(Hls.Events.ERROR, (_, d) => { if (d.fatal) { hls?.destroy(); hls = null; setTimeout(play, 2500); } });
    hls.loadSource(`/preview-live/${s.id}/index.m3u8`);
    hls.attachMedia(video);
    video.muted = true;
    video.play().catch(() => {});
  };
  const chat = s.chat?.mode === "off" ? null : chatBox(s);
  const draw = async () => {
    s = (await act("streams")).find((x) => x.id === id) || s;
    const h = s.health || {}, url = liveURL(s), ended = s.state === "ended";
    top.replaceChildren(el("a", {class: "back", href: "#/live"}, icon("arrow-start"), "Live"), el("div", {class: "page-head"}, el("h1", {text: s.title}), status(...STATE[s.state])),
      el("div", {class: "ui-actions"}, url ? button("Copy link", () => copy(url, "Link copied."), {ico: "link"}) : linkButton("Get a public address", "#/reach", {ico: "globe"}), ended ? null : button("New key", async () => { if (s.state !== "live" || await confirm("Make a new key?", "The old key stops working and the encoder has to reconnect.", "New key", "default")) act("stream.rotate_key", {stream: s.id}).then(keyDialog, fail); }, {ico: "refresh"}),
        ended ? (s.replay_video ? linkButton("Open the replay", "#/video/" + s.replay_video, {ico: "video"}) : null) : button("Edit", () => editStream(s), {variant: "outline"}),
        ended ? button("Delete", async () => { if (await confirm("Delete this stream and its chat?", s.replay_video ? "The replay stays." : "", "Delete")) act("stream.delete", {stream: s.id}).then(() => go("#/live"), fail); }, {variant: "quiet"}) : button(s.state === "scheduled" ? "Cancel it" : "End stream", async () => { if (await confirm(s.state === "scheduled" ? "Cancel this stream?" : "End the stream for everyone?", s.replay ? "The replay is made after that." : "There is no replay.", s.state === "scheduled" ? "Cancel it" : "End it")) act("stream.stop", {stream: s.id}).then(draw, fail); }, {variant: "danger"})));
    if (s.state === "live") { if (!stage.contains(video)) stage.replaceChildren(video); play(); } else { hls?.destroy(); hls = null; stage.replaceChildren(empty("live", s.state === "scheduled" ? "Waiting for your encoder" : s.state === "reconnecting" ? "The encoder dropped" : "The stream has ended", s.state === "scheduled" ? "Start streaming in OBS. Viewers see it a few seconds later, and so do you, here." : s.state === "reconnecting" ? "Viewers see that you're reconnecting. It ends by itself if nothing comes back." : s.replay && !s.replay_video ? "The replay is being made." : "")); }
    const up = S.settings.uplink_mbps, need = ((h.kbps || 0) * (h.readers || 0)) / 1000;
    health.hidden = !h.online;
    health.replaceChildren(...[["Watching", h.readers], ["Picture", (h.tracks || []).join(", ")], ["From your encoder", (h.kbps / 1000).toFixed(1) + " Mb/s"], ["To viewers, about", need.toFixed(1) + " Mb/s" + (up ? ` of your ${up}` : "")], ["Time live", s.started ? dur((Date.now() - new Date(s.started)) / 1000) : ""], ["Reconnects", h.reconnects], ["Broken frames", h.frame_errors]].flatMap(([k, v]) => [el("dt", {text: k}), el("dd", {text: String(v ?? "")})]));
  };
  await draw();
  const timer = setInterval(() => draw().catch(() => {}), 5000);
  return {node: [top, el("div", {class: "control", "data-chat": !!chat}, el("div", {class: "ui-stack"}, stage, health), chat?.node)], refresh: draw, on: ["stream"], destroy: () => { clearInterval(timer); hls?.destroy(); chat?.stop(); }};
}
function editStream(s) {
  const x = form(s);
  const d = dialog("Edit stream", el("form", {id: "ed-stream", class: "ui-form", onsubmit: async (e) => { e.preventDefault(); try { const a = x.args(); if (!a.scheduled) delete a.scheduled; await act("stream.update", {stream: s.id, ...a}); d.close(); say("Saved."); go("#/live/" + s.id); } catch (err) { fail(err); } }}, x.nodes), {actions: [button("Save", null, {variant: "primary", attrs: {type: "submit", form: "ed-stream"}})]});
}

function chatBox(s) {
  const log = el("ol", {class: "msgs", role: "log", tabindex: "0", "aria-label": "Chat"}), t = text("", {maxlength: 300, placeholder: "Write as the creator", "aria-label": "Message", autocomplete: "off"}), reps = el("div");
  const rows = new Map();
  const drop = (seq) => { rows.get(seq)?.remove(); rows.delete(seq); };
  const add = (m) => {
    if (m.deletes) return drop(m.deletes);
    if (rows.has(m.seq)) return;
    const mine = m.role === "creator", stick = log.scrollHeight - log.scrollTop - log.clientHeight < 40;
    const n = el("li", {class: "msg", "data-role": m.role}, el("b", {text: m.handle || ""}), m.text, iconButton("Moderate", "more", async (e) => {
      const v = await choose(e.currentTarget, {title: m.handle || "Message", options: [{value: "del", label: "Remove the message"}, ...(mine ? [] : [{value: 5, label: "Mute for 5 minutes"}, {value: 1440, label: "Mute for a day"}, s.chat?.mode === "approved" && {value: "ok", label: "Let them write"}, {value: "ban", label: "Ban from this channel"}])].filter(Boolean)});
      try {
        if (v === "del") { await act("chat.delete", {stream: s.id, seq: m.seq}); drop(m.seq); }
        else if (v === "ban") { if (await confirm(`Ban ${m.handle}?`, "They can't chat or comment on this channel any more. You can undo it under Comments.", "Ban")) { await act("chat.ban", {channel: s.channel, handle: m.handle}); await act("chat.delete", {stream: s.id, seq: m.seq}); drop(m.seq); say("Banned."); } }
        else if (v === "ok") { await act("chat.approve", {stream: s.id, handle: m.handle}); say(`${m.handle} can write.`); }
        else if (v) { await act("chat.mute", {stream: s.id, handle: m.handle, minutes: v}); say("Muted."); }
      } catch (err) { fail(err); }
    }));
    rows.set(m.seq, n);
    log.append(n);
    if (stick) log.scrollTop = log.scrollHeight;
  };
  const load = async () => {
    const h = await act("chat.history", {stream: s.id}), seen = new Set((h.messages || []).map((m) => m.seq));
    for (const k of [...rows.keys()]) if (!seen.has(k)) drop(k);
    (h.messages || []).forEach(add);
    reps.replaceChildren(...((h.reports || []).length ? [el("a", {class: "ui-status", "data-tone": "warning", href: "#/comments/reports", text: `${h.reports.length} reported`})] : []));
  };
  load().catch(fail);
  const timer = setInterval(() => load().catch(() => {}), 2500);
  return {stop: () => clearInterval(timer), node: el("section", {class: "ui-card chat", "aria-label": "Live chat"}, el("div", {class: "panel-head"}, el("h2", {text: "Live chat"}), reps), log, s.state === "ended" ? null : el("form", {class: "chat-form", onsubmit: working(async () => { if (!t.value.trim()) return; await act("chat.send", {stream: s.id, text: t.value}); t.value = ""; load(); })}, t, el("button", {class: "ui-button ui-icon-button", type: "submit", "aria-label": "Send", "data-variant": "primary"}, icon("send"))))};
}
