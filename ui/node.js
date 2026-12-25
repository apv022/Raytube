// This node: first steps, the public address, space, bandwidth, privacy, backups and devices.
import {el, act, req, S, refresh, icon, button, iconButton, dialog, bytes, dur, ago, plural, say, fail, copy, go, head, card, empty, field, text, area, select, check, file, status, note, row, group, toggleRow, confirm, working, bars, linkButton, stamp, publicBase} from "./common.js";
import {channelForm} from "./channels.js";
import {addDialog} from "./videos.js";
import * as prefs from "../web/look.js";
import {choose} from "../ui/js/choice.js";

const set = async (args) => { S.settings = await act("settings.update", args); };
const PORT = "127.0.0.1:8743";
const kind = (u) => (!u ? "" : /\.onion(:\d+)?$/.test(u) ? "onion" : /^https?:\/\/(localhost|127\.|\[::1\])/.test(u) ? "local" : u.startsWith("https:") ? "https" : "http");

// --- first steps ---
export async function setup() {
  S.status = await act("status");
  const vs = await act("videos"), ch = S.channels[0], p = S.status.public || {}, name = text(S.settings.node_name === "RayTube" ? "" : S.settings.node_name, {maxlength: 80, placeholder: "For example: Lena's videos", "aria-label": "Name of this node"});
  const step = (n, title, done, ...kids) => el("li", {class: "ui-card step", "data-done": !!done}, el("span", {class: "step-n", "aria-hidden": "true"}, done ? icon("check") : n), el("div", {class: "ui-stack"}, el("h2", {text: title}), kids));
  const finish = async () => { await set({setup_done: true}); go("#/videos"); };
  return {node: [head("Welcome to RayTube"), el("p", {class: "ui-lede narrow", text: "This computer is about to become your own video site. Nobody else runs it, and nothing is public until you say so."}),
    S.status.ffmpeg?.error ? note("danger", el("p", {text: "RayTube needs FFmpeg to prepare videos, and it isn't on this computer. Install the ffmpeg package, then start RayTube again."})) : null,
    el("ol", {class: "steps narrow"},
      step(1, "Make your channel", ch, ch ? el("p", {}, `${ch.name} is ready. `, el("a", {href: "#/channel/" + ch.id, text: "Add a picture"})) : [el("p", {class: "ui-muted", text: "A name and a key that stays on this computer. No account, no e-mail."}), channelForm(async () => go("#/setup"))]),
      step(2, "Choose who can reach it", p.open && S.settings.public_url, p.open && S.settings.public_url ? el("p", {}, "People can watch at ", el("code", {text: S.settings.public_url}), ".") : [el("p", {class: "ui-muted", text: "For now only your own devices can watch, through Sol. You can stay like that, or open your public videos to everyone."}), linkButton("Open it to everyone", "#/reach", {ico: "globe"})]),
      step(3, "Publish something", vs.length, vs.length ? el("p", {}, `${plural(vs.length, "video")} on this node.`) : [el("p", {class: "ui-muted", text: "Any file from a phone or camera will do. RayTube makes the sizes viewers need."}), button("Upload a video", () => (S.channels.length ? addDialog() : say("Make your channel first.", {tone: "danger"})), {ico: "upload"})]),
      step(4, "Name this node", S.settings.node_name !== "RayTube", el("form", {class: "ui-input-group", onsubmit: working(async () => { await set({node_name: name.value.trim()}); say("Saved."); go("#/setup"); })}, name, button("Save", null, {attrs: {type: "submit"}})), el("p", {class: "ui-hint", text: "Visitors see it. It doesn't have to be your own name."}))),
    el("div", {class: "ui-actions"}, button(ch ? "Go to the Studio" : "Skip for now", () => finish().catch(fail), {variant: ch ? "primary" : "quiet"}))]};
}

// --- the public address ---
export async function reach() {
  S.status = await act("status");
  const p = S.status.public || {}, u = S.settings.public_url, k = kind(u), sol = S.status.in_sol;
  const url = text(u && k !== "onion" ? u : "", {type: "url", placeholder: "https://videos.example", required: true}), listen = text(S.settings.public_listen || PORT);
  const turnOn = async () => { if (!p.open) await set({public_listen: S.settings.public_listen || PORT}); };
  const onion = working(async () => {
    await turnOn();
    const r = await act("public.onion");
    if (r.approval) { say("Approve it in Sol's Inbox. This page notices when it's done."); waitForOnion(); }
    else if (r.address) { await refresh(); say("Your address is ready."); go("#/reach"); }
    else { say("Tor is publishing it. This takes a minute or two."); waitForOnion(); }
  });
  return {node: [el("a", {class: "back", href: "#/node"}, icon("arrow-start"), "This node"), el("h1", {text: "Public address"}),
    el("div", {class: "ui-stack narrow", "data-gap": "lg"},
      p.open && u ? note(k === "local" ? "warning" : "success", el("p", {}, el("strong", {text: "Open. "}), k === "local" ? "This address only works on this computer." : k === "onion" ? "Anyone with Tor Browser can watch, and nobody learns where you are." : "Anyone with a browser can watch."), el("p", {class: "id"}, el("code", {text: u}), iconButton("Copy", "copy", () => copy(u)))) : p.open ? note("warning", el("p", {text: "Your public pages are running, but RayTube doesn't know their address, so links can't be shared. Pick one below."})) : note("info", el("p", {}, el("strong", {text: "Only your own devices can watch. "}), "Your public videos are ready for the day you open up.")),
      card("With Tor", el("p", {text: "Sol gives you an address that works from any network, without a domain, a fee or a change to your router. It hides where you are. People need Tor Browser, and videos start a little slower."}), sol ? el("div", {class: "ui-actions"}, button(k === "onion" ? "Check it again" : "Get an address through Tor", onion, {variant: k ? null : "primary", ico: "shield"})) : el("p", {class: "ui-hint", text: "This works when RayTube runs in Sol. On its own, point an onion service at the address under “Your own way”."})),
      card("Your own way", el("p", {text: "Already have a domain, or a tunnel you trust? Send its HTTPS traffic to RayTube on this computer. Only published videos, comments and chat are on that side, never the Studio."}), el("p", {class: "ui-hint", text: "With a domain, whoever runs it can see visitors and your home connection may be visible to them."}),
        el("form", {class: "ui-form", onsubmit: working(async () => { await set({public_listen: listen.value.trim(), public_url: url.value.trim()}); say("Open."); go("#/reach"); })}, field("Address people will use", url), field("RayTube listens on", listen, "On this computer only. Send your proxy's traffic here."), el("div", {class: "ui-actions"}, button("Open it", null, {variant: "outline", attrs: {type: "submit"}})))),
      p.open || u ? card("Close it", el("p", {text: "Everyone else loses access until you open it again. Mirrors keep playing the copies they have."}), el("div", {class: "ui-actions"}, button("Close to the public", async () => { if (await confirm("Close your node to the public?", "Links stop working until you open it again.", "Close it")) { try { await set({public_listen: "", public_url: ""}); go("#/reach"); } catch (e) { fail(e); } } }))) : null)], destroy: () => clearTimeout(onionTimer)};
}
let onionTimer = 0;
function waitForOnion(n = 0) {
  clearTimeout(onionTimer);
  onionTimer = setTimeout(async () => {
    try { const r = await act("public.onion"); if (r.address) { await refresh(); say("Your address is ready."); return go("#/reach"); } } catch { /* not yet */ }
    if (n < 60) waitForOnion(n + 1);
  }, 5000);
}

// --- hub ---
export async function node() {
  S.status = await act("status");
  const st = S.status, s = S.settings, sto = st.storage || {}, eg = st.egress || {}, ff = st.ffmpeg || {}, u = s.public_url;
  const used = sto.used_bytes || 0, quota = s.node_quota_bytes, free = sto.disk_free_bytes || 0;
  const week = Object.entries(eg.daily || {}).filter(([d]) => new Date(d) > Date.now() - 30 * 864e5).reduce((a, [, v]) => a + v, 0);
  const jobs = st.jobs || {}, busy = (jobs.queued || 0) + (jobs.running || 0);
  return {node: [head("This node"), el("div", {class: "ui-stack narrow", "data-gap": "lg"},
    ff.error ? note("danger", el("p", {text: ff.error})) : null, ff.sandbox && /none|off/i.test(ff.sandbox) ? note("warning", el("p", {text: "Uploads are prepared without a sandbox on this computer (it needs bubblewrap, or Linux user namespaces). Only bring in files from people you trust."})) : null, free && free < 5e9 ? note("warning", el("p", {text: `Only ${bytes(free)} is left on the disk.`})) : null,
    group("People", row("Public address", u ? u.replace(/^https?:\/\//, "") : "Only your own devices can watch", u && st.public?.open ? status("success", "Open") : status("neutral", "Closed"), "#/reach"), row("Network", "Who you follow, and copies you keep for others", null, "#/network"), row("Name and description", s.node_name, null, nameDialog), row("Devices", "Which of your devices may use the Studio", null, "#/devices"), row("First steps", "The checklist from the start", null, "#/setup")),
    card("Space", el("progress", {class: "ui-progress", max: quota || used + free || 1, value: used, "aria-label": "Space used"}), el("p", {text: `${bytes(used)} used${sto.mirrored_bytes ? `, ${bytes(sto.mirrored_bytes)} of it copies for others` : ""}. ${bytes(free)} free on this disk${quota ? `, and RayTube stops at ${bytes(quota)}` : ""}.`}), el("p", {class: "ui-hint", text: "An hour of 1080p video takes about 3 to 4 GB with all its sizes."}), el("div", {class: "ui-actions"}, button("Limits", limits, {size: "sm"}))),
    card("Upload speed", bars(eg.daily, {label: "sent to viewers", format: bytes}), el("p", {text: s.uplink_mbps ? `Your connection sends ${s.uplink_mbps} Mb/s. That is about ${Math.max(1, Math.floor(s.uplink_mbps / 3))} people at 720p, or ${Math.max(1, Math.floor(s.uplink_mbps / 1))} at 360p, at the same moment. When it's nearly full, players go to a mirror first.` : "Tell RayTube how fast your connection sends, and it can point viewers to mirrors before it gets full."}), el("div", {class: "ui-actions"}, button(s.uplink_mbps ? "Change the speed" : "Set the speed", speed, {size: "sm"}))),
    group("Privacy", toggleRow("Let other sites show your videos", "The embed player on other people's pages.", !s.no_embeds, (v) => set({no_embeds: !v})), toggleRow("Allow guest chat", "Live chats may let people write without picking a name.", !!s.guest_chat, (v) => set({guest_chat: v})), row("What is kept about viewers", "Plays and bytes for each day and video. No addresses, no names, no list of who watched what. Comments and chats keep the name a person picked.", null)),
    group("Safekeeping", row("Backups", "Your channels' keys exist only here until you make one", null, "#/backup"), toggleRow("Keep original uploads", "Lets you undo cuts and make better versions later. Takes about as much space again.", !!s.keep_originals, (v) => set({keep_originals: v}))),
    group("Look", row("Theme", "", {auto: "Match device", light: "Light", dark: "Dark"}[prefs.load().theme], async (e) => { const v = await choose(e.currentTarget, {title: "Theme", value: prefs.load().theme, options: [{value: "auto", label: "Match device"}, {value: "light", label: "Light"}, {value: "dark", label: "Dark"}]}); if (v) { prefs.set("theme", v); go("#/node"); } })),
    el("details", {class: "ui-disclosure"}, el("summary", {text: "Technical details"}), el("div", {class: "ui-stack"}, el("dl", {class: "ui-dl"}, [["FFmpeg", ff.error || `${ff.version}, ${ff.encoder}`], ["Sandbox", ff.sandbox || "none"], ["Jobs", busy ? `${busy} waiting or running` : "None"], ["Live server", st.live?.running ? `mediamtx ${st.live.version} on ${st.live.rtmp}` : "Off"], ["Public listener", st.public?.open ? st.public.listen : "Off"], ["Data", sto.data_dir], ["System", st.os]].flatMap(([k, v]) => [el("dt", {text: k}), el("dd", {text: String(v || "")})])), el("div", {class: "ui-actions"}, button("Advanced settings", advanced, {size: "sm"})))))]};
}
function form(title, nodes, save, hint) {
  const id = "nf" + Date.now(), b = button("Save", null, {variant: "primary", attrs: {type: "submit", form: id}});
  const d = dialog(title, el("form", {id, class: "ui-form", onsubmit: async (e) => { e.preventDefault(); b.disabled = true; try { await set(save()); d.close(); say("Saved."); go("#/node"); } catch (err) { fail(err); } b.disabled = false; }}, hint ? el("p", {class: "ui-muted", text: hint}) : null, nodes), {actions: [b]});
}
function nameDialog() { const n = text(S.settings.node_name, {maxlength: 80, required: true}), a = area(S.settings.about, {maxlength: 1000, rows: 4}); form("Name and description", [field("Name", n), field("Description", a, "Shown on “About this node”. It doesn't have to say who you are.")], () => ({node_name: n.value.trim(), about: a.value.trim()})); }
const gb = (v) => text(v ? String(+(v / 1e9).toFixed(1)) : "", {type: "number", min: 0, step: 0.1, inputmode: "decimal", placeholder: "No limit"}), toB = (i) => Math.round(Number(i.value || 0) * 1e9);
function limits() { const s = S.settings, a = gb(s.node_quota_bytes), b = gb(s.channel_quota_bytes), c = gb(s.max_upload_bytes), d = gb(s.mirror_max_bytes); form("Space limits, in GB", [field("Everything together", a), field("Each channel", b), field("One upload", c), field("Copies for others", d)], () => ({node_quota_bytes: toB(a), channel_quota_bytes: toB(b), max_upload_bytes: toB(c), mirror_max_bytes: toB(d)}), "Nothing is deleted when you lower a limit. New files are refused until there is room."); }
function speed() { const a = text(S.settings.uplink_mbps || "", {type: "number", min: 0, step: 0.1, inputmode: "decimal", placeholder: "Not set"}); form("Upload speed", field("Mb/s", a, "Your internet contract or a speed test says it. It's the smaller number, upload and not download."), () => ({uplink_mbps: Number(a.value || 0)})); }
function advanced() {
  const s = S.settings, r = select([1, 2, 3, 4, 5].map((n) => [n, `${n} ${n === 1 ? "size" : "sizes"}`]), s.max_renditions), t = text(s.job_threads, {type: "number", min: 1, max: 64}), m = text(s.job_timeout_minutes, {type: "number", min: 1}), l = text(s.public_listen, {placeholder: PORT}), k = text(s.tor_socks, {placeholder: "Found by itself"});
  form("Advanced settings", [field("Sizes made for each video", r, "More sizes suit more connections, and take more space and time."), field("Processor threads for one video", t), field("Give up on a video after (minutes)", m), field("Public pages listen on", l, "This computer only. Empty turns them off."), field("Tor's SOCKS port", k, "Used to reach .onion nodes. For example 127.0.0.1:9050.")], () => ({max_renditions: Number(r.value), job_threads: Number(t.value), job_timeout_minutes: Number(m.value), public_listen: l.value.trim(), tor_socks: k.value.trim()}));
}

// --- backups ---
export async function backup() {
  const bs = await act("backups"), pass = text("", {type: "password", autocomplete: "new-password", minlength: 8}), again = text("", {type: "password", autocomplete: "new-password"}), f = file(".rtbackup,.gz,.tgz", {required: true}), rp = text("", {type: "password", autocomplete: "off"});
  return {node: [el("a", {class: "back", href: "#/node"}, icon("arrow-start"), "This node"), el("h1", {text: "Backups"}), el("div", {class: "ui-stack narrow", "data-gap": "lg"},
    note(bs.length ? "info" : "warning", el("p", {text: bs.length ? `Last one ${ago(bs[0].at)}. Keep a copy somewhere else than this computer.` : "There is no backup yet. If this disk fails, your channels are gone for good, because their keys are only here."})),
    card("Make a backup", el("p", {class: "ui-muted", text: "Everything on this node: channels and keys, videos, captions, comments, playlists and settings. Copies you keep for others are left out."}), el("form", {class: "ui-form", onsubmit: working(async () => { if (pass.value && pass.value !== again.value) throw new Error("The two passphrases aren't the same."); if (!pass.value && !(await confirm("Make it without a passphrase?", "Whoever gets the file can publish as you.", "Make it anyway", "default"))) return; const b = await act("backup", {passphrase: pass.value}); say(`Made ${b.name}, ${bytes(b.size)}.`); go("#/backup"); })}, field("Passphrase", pass, "Locks the file. There is no way to open it without this, so write it down."), field("The same again", again), el("div", {class: "ui-actions"}, button("Make a backup", null, {variant: "primary", attrs: {type: "submit"}})))),
    bs.length ? card("On this computer", el("ul", {class: "links"}, bs.map((b) => el("li", {}, icon(b.sealed ? "lock" : "file"), el("span", {class: "grow"}, el("strong", {text: stamp(b.at)}), el("br"), el("span", {class: "ui-muted", text: `${bytes(b.size)}${b.sealed ? "" : " · no passphrase"}`})), linkButton("Download", "/api/backups/" + encodeURIComponent(b.name), {"data-size": "sm", download: ""}), button("Delete", async () => { if (await confirm("Delete this backup?", stamp(b.at), "Delete")) act("backup.delete", {name: b.name}).then(() => go("#/backup"), fail); }, {size: "sm", variant: "quiet"}))))) : null,
    card("Restore", el("p", {class: "ui-muted", text: "Puts a backup in place of what this node holds now. What is here is set aside in the data folder first, not deleted. Videos that were on this node after the backup was made won't show."}), el("form", {class: "ui-form", onsubmit: working(async () => { if (!(await confirm("Restore this backup?", "It takes the place of the channels, videos and settings on this node.", "Restore"))) return; say("Restoring. Don't close RayTube."); await req("/api/restore", {method: "POST", headers: {"X-Passphrase": encodeURIComponent(rp.value)}, body: f.files[0]}); await refresh(); say("Restored."); go("#/videos"); })}, field("Backup file", f), field("Its passphrase", rp), el("div", {class: "ui-actions"}, button("Restore", null, {attrs: {type: "submit"}})))))]};
}

export async function devices() {
  const ds = await act("devices");
  return {node: [el("a", {class: "back", href: "#/node"}, icon("arrow-start"), "This node"), el("h1", {text: "Devices"}), el("div", {class: "ui-stack narrow"}, el("p", {class: "ui-muted", text: "All your devices in Sol can watch and share your library. Only the ones you turn on here can publish, delete and change settings, so a lost phone can't take your channel with it."}),
    el("div", {class: "ui-settings"}, el("div", {class: "ui-settings-group"}, ds.map((d) => (d.this ? row(d.name || "This computer", "Runs RayTube", status("success", "Always")) : toggleRow(d.name || d.id, d.asked && !d.edits ? "Asked " + ago(d.asked) : "", !!d.edits, async (v) => { await act("device.allow", {device: d.id, remove: !v}); say(v ? "It can use the Studio now." : "It can only watch now."); }))))), ds.length < 2 ? el("p", {class: "ui-hint", text: "Another device shows up here when it first tries to open the Studio."}) : null)], on: ["asker"], reload: true};
}
