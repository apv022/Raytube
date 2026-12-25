// Videos: the list, adding new ones, and the editor.
import {el, add, act, req, S, icon, button, iconButton, dialog, bytes, dur, ago, plural, say, fail, copy, go, head, card, empty, field, text, area, select, check, file, status, note, row, group, confirm, working, channelOf, channelPick, needChannel, publicBase, thumbOf, bars, localTime, fromLocal, stamp, linkButton, VIS, POLICY, LABELS, LICENCES, langOptions, langName} from "./common.js";
import * as uploads from "./uploads.js";
import {choose} from "../ui/js/choice.js";
import {Player} from "../web/player.js";

const watchURL = (v) => (publicBase() && v.visibility !== "private" && v.status === "ready" ? `${publicBase()}/w/${v.channel}/${v.id}` : "");
const VISIBLE = {public: ["success", "Public"], unlisted: ["neutral", "Unlisted"], private: ["neutral", "Private"]};
function stateOf(v) {
  if (v.status === "failed") return status("danger", "Failed");
  if (v.status !== "ready") return status("info", v.progress > 0 ? `Preparing ${Math.round(v.progress * 100)}%` : "Waiting its turn");
  if (v.working) return status("info", v.progress > 0 ? `New version ${Math.round(v.progress * 100)}%` : "New version waiting");
  if (v.publish_at && new Date(v.publish_at) > new Date()) return status("warning", "Publishes " + stamp(v.publish_at));
  return status(...VISIBLE[v.visibility]);
}

export async function videos() {
  if (!S.channels.length) return {node: [head("Videos"), needChannel()]};
  const list = el("ul", {class: "ui-media-list"}), find = el("input", {class: "ui-input", type: "search", placeholder: "Find a video", "aria-label": "Find a video", oninput: () => draw()});
  const pick = select([["", "All channels"], ...S.channels.map((c) => [c.id, c.name])], "", {"aria-label": "Channel", onchange: () => draw()});
  let all = [];
  const draw = () => {
    const q = find.value.trim().toLowerCase(), vs = all.filter((v) => (!pick.value || v.channel === pick.value) && (!q || (v.title + " " + (v.tags || []).join(" ")).toLowerCase().includes(q)));
    list.replaceChildren(...(vs.length ? vs.map((v) => el("li", {class: "ui-media-row vrow", "data-video": v.id}, el("a", {class: "ui-media-main", href: "#/video/" + v.id}, thumbOf(v),
      el("span", {class: "ui-media-text"}, el("span", {class: "ui-media-title", text: v.title}), el("span", {class: "ui-media-sub"}, stateOf(v), v.status === "failed" ? " " + (v.error || "") : ` ${plural(v.views, "play")} · ${bytes(v.bytes || v.src_bytes)}${S.channels.length > 1 ? " · " + (channelOf(v.channel)?.name || "") : ""}`))),
    iconButton("More about " + v.title, "more", (e) => menu(e.currentTarget, v)))) : [empty("video", all.length ? "No match" : "No videos yet", all.length ? "" : "Upload a file, or bring one in from the web.", all.length ? null : button("Upload", () => addDialog(), {variant: "primary", ico: "upload"}))]));
  };
  const menu = async (a, v) => {
    const url = watchURL(v), x = await choose(a, {title: v.title, options: [{value: "edit", label: "Edit"}, v.status === "ready" && {value: "watch", label: "Watch"}, url && {value: "copy", label: "Copy link"}, v.status === "failed" && {value: "retry", label: "Try again"}, {value: "del", label: "Delete…"}].filter(Boolean)});
    if (x === "edit") go("#/video/" + v.id);
    if (x === "watch") v.visibility === "private" ? go("#/video/" + v.id) : location.assign(`/w/${v.channel}/${v.id}`);
    if (x === "copy") copy(url, "Link copied.");
    if (x === "retry") act("video.retry", {video: v.id}).then(load, fail);
    if (x === "del" && await removeVideo(v)) load();
  };
  const load = async () => { all = await act("videos"); draw(); };
  await load();
  return {node: [head("Videos", button("Bring in from the web", () => importDialog(), {variant: "outline", ico: "globe"}), button("Upload", () => addDialog(), {variant: "primary", ico: "upload"})), all.length > 4 || S.channels.length > 1 ? el("div", {class: "tools"}, find, S.channels.length > 1 ? pick : null) : null, list], refresh: load, on: ["video", "progress", "deleted"]};
}
async function removeVideo(v) {
  if (!(await confirm(`Delete “${v.title}”?`, `Its files, comments and ${plural(v.views, "play")} go for good. Mirrors are told to drop their copies too, but nobody can take back a copy someone saved.`, "Delete for good"))) return false;
  try { await act("video.delete", {video: v.id}); say("Deleted."); return true; } catch (e) { fail(e); return false; }
}

export function addDialog(files) {
  const f = file("video/*,audio/*,.mkv,.mov,.mp4,.webm,.avi", {multiple: true, required: true}), ch = channelPick(), title = text("", {maxlength: 120}), desc = area("", {maxlength: 5000, rows: 3}), vis = select(VIS, "public"), at = el("input", {class: "ui-input", type: "datetime-local"});
  const one = el("div", {class: "ui-stack", "data-gap": "sm"}, field("Title", title), field("Description (optional)", desc, "Lines like “0:00 Start” become chapters.")), many = el("p", {class: "ui-hint", hidden: true});
  const picked = () => { const n = f.files.length; one.hidden = n > 1; many.hidden = n < 2; many.textContent = `${n} files. Each takes its file name as its title; you can change the details while they upload.`; title.required = n < 2; if (n === 1 && !title.value) title.value = nameOf(f.files[0]); };
  f.addEventListener("change", picked);
  const go1 = button("Upload", null, {variant: "primary", attrs: {type: "submit", form: "add-video"}});
  const d = dialog("Upload", el("form", {id: "add-video", class: "ui-form", onsubmit: (e) => {
    e.preventDefault();
    const base = {channel: ch.value, visibility: vis.value, publish_at: fromLocal(at.value)};
    for (const x of f.files) uploads.add(x, {...base, title: f.files.length > 1 ? nameOf(x) : title.value.trim(), description: f.files.length > 1 ? "" : desc.value});
    d.close();
  }}, field("Files", f, `Up to ${bytes(S.settings.max_upload_bytes)} each. If the connection drops, the upload carries on where it stopped.`), one, many, S.channels.length > 1 ? field("Channel", ch) : null, field("Who can see it", vis), field("Publish later (optional)", at, "Leave empty to publish as soon as it's ready."),
    el("p", {class: "ui-hint", text: "Upload what you made or have the right to share. The node checks each file and makes the sizes viewers need, which takes a while on a small computer."})), {actions: [go1]});
  if (files) { f.files = files; picked(); }
}
const nameOf = (f) => f.name.replace(/\.[^.]+$/, "").replace(/[_]+/g, " ").slice(0, 120) || "Video";

function importDialog() {
  const url = text("", {type: "url", inputmode: "url", required: true, placeholder: "https://…"}), ch = channelPick(), title = text("", {maxlength: 120}), vis = select(VIS, "private"), own = check("I made this, or I'm allowed to publish it", false, "", {required: true});
  const go1 = button("Bring it in", null, {variant: "primary", attrs: {type: "submit", form: "import-video"}});
  const d = dialog("Bring in from the web", el("form", {id: "import-video", class: "ui-form", onsubmit: async (e) => {
    e.preventDefault();
    go1.disabled = true;
    go1.setAttribute("aria-busy", "true");
    try { const vs = await act("video.import_url", {channel: ch.value, url: url.value.trim(), title: title.value.trim(), visibility: vis.value}); d.close(); say(vs.length > 1 ? `Bringing in ${vs.length} videos.` : "Bringing it in."); go("#/videos"); } catch (err) { fail(err); }
    go1.disabled = false;
    go1.removeAttribute("aria-busy");
  }}, field("Address", url, "A video file, a PeerTube video, or a whole PeerTube channel to move it here."), field("Title (optional)", title, "Left empty, it takes the one it has."), S.channels.length > 1 ? field("Channel", ch) : null, field("Who can see it", vis), own), {actions: [go1]});
}

// --- the editor ---
export async function video([id, tab = "details"]) {
  const v = (await act("videos")).find((x) => x.id === id);
  if (!v) return {node: empty("video", "That video is gone", "", linkButton("All videos", "#/videos"))};
  const url = watchURL(v), ready = v.status === "ready", pl = ready ? player(v) : null;
  const tabs = [["details", "Details"], ready && ["captions", "Captions"], ready && ["edit", "Picture and cut"], ["reach", "Reach"]].filter(Boolean);
  const body = {details, captions, edit, reach}[tab] || details;
  const head1 = el("div", {class: "v-top"}, pl ? pl.root : el("span", {class: "thumb"}, icon("video")), el("div", {class: "ui-stack", "data-gap": "sm"}, el("a", {class: "back", href: "#/videos"}, icon("arrow-start"), "Videos"), el("h1", {text: v.title}), el("p", {}, stateOf(v), " ", el("span", {class: "ui-muted", text: [dur(v.duration), v.height ? v.height + "p" : "", bytes(v.bytes || v.src_bytes)].filter(Boolean).join(" · ")})),
    v.status === "failed" ? note("danger", el("p", {text: v.error || "It couldn't be prepared."}), button("Try again", working(async () => { await act("video.retry", {video: v.id}); go("#/videos"); }), {size: "sm"})) : null, v.error && v.status === "ready" ? note("warning", el("p", {text: v.error})) : null,
    el("div", {class: "ui-actions"}, ready && v.visibility !== "private" ? linkButton("Watch", `/w/${v.channel}/${v.id}`, {ico: "play"}) : null, url ? button("Copy link", () => copy(url, "Link copied."), {ico: "link"}) : ready && v.visibility !== "private" ? linkButton("Get a public address", "#/reach", {ico: "globe"}) : null,
      iconButton("More", "more", async (e) => { const x = await choose(e.currentTarget, {title: v.title, options: [ready && {value: "replace", label: "Replace the file…", hint: "Keeps the link, comments and plays"}, {value: "del", label: "Delete…"}].filter(Boolean)}); if (x === "del" && await removeVideo(v)) go("#/videos"); if (x === "replace") replaceDialog(v); }))));
  return {node: [head1, el("nav", {class: "ui-tablinks", "aria-label": "Video"}, tabs.map(([k, t]) => el("a", {href: `#/video/${id}/${k}`, "aria-current": k === tab ? "page" : null, text: t}))), await body(v, pl)], destroy: () => pl?.destroy(), on: v.status !== "ready" || v.working ? ["video"] : [], dirty: () => !!document.querySelector("form[data-dirty]")};
}
function player(v) {
  const p = new Player({title: v.title, poster: `/preview/${v.id}/thumb.jpg?${(v.manifest_sha256 || "").slice(0, 8)}`, duration: v.duration, chapters: v.chapters || [], embed: true, url: (f) => `/preview/${v.id}/${f}`, RT: (window.RT = {})});
  Object.assign(window.RT, {player: p, video: p.video});
  fetch(`/preview/${v.id}/manifest.json`, {credentials: "same-origin"}).then((r) => r.json()).then((m) => {
    p.setVideo({ch: v.channel, vid: v.id, manifest: m, bases: [""]});
  }).catch(() => {});
  return p;
}
function replaceDialog(v) {
  const f = file("video/*,.mkv,.mov,.mp4,.webm,.avi", {required: true});
  const d = dialog("Replace the file", el("form", {id: "rep", class: "ui-form", onsubmit: (e) => { e.preventDefault(); uploads.add(f.files[0], {title: v.title}, {replace: v.id}); d.close(); }}, el("p", {text: "The link, comments, captions and plays stay. The old version keeps playing until the new one is ready."}), field("New file", f)), {actions: [button("Upload", null, {variant: "primary", attrs: {type: "submit", form: "rep"}})]});
}
const clock = (s) => dur(s);
const secs = (t) => { t = t.trim(); if (/^\d+(\.\d+)?$/.test(t)) return Number(t); if (!/^\d{1,2}(:\d{1,2}){1,2}(\.\d+)?$/.test(t)) return NaN; return t.split(":").reduce((a, x) => a * 60 + Number(x), 0); };

async function details(v, pl) {
  const c = channelOf(v.channel) || {};
  const title = text(v.title, {maxlength: 120, required: true}), desc = area(v.description, {maxlength: 5000, rows: 6}), vis = select(VIS, v.visibility), at = el("input", {class: "ui-input", type: "datetime-local", value: localTime(v.publish_at)});
  const tags = text((v.tags || []).join(", "), {placeholder: "woodworking, hand tools"}), cat = select([["", "None"], ...Object.entries(LABELS)], v.category || ""), lang = select(langOptions(v.language), v.language || ""), lic = select([["", "Not said"], ...Object.entries(LICENCES)], v.licence || "");
  const sens = text(v.sensitive, {maxlength: 200, placeholder: "For example: flashing lights, blood"}), down = check("Offer a download button", !v.no_download, "Leaving this off hides the button. It doesn't stop people from recording."), com = select([["", `The channel's choice (${(POLICY.find(([k]) => k === (c.comments || "registered")) || [])[1]})`], ...POLICY], v.comments || ""), pin = check("Ask mirrors to keep this one first", !!v.pinned, "For mirrors that don't have room for everything.");
  const chap = el("div", {class: "chapters"}), own = v.chapters?.length;
  const line = (x = {}) => { const t = text(x.at != null ? clock(x.at) : "", {class: "ui-input t", placeholder: "0:00", "aria-label": "Start time", inputmode: "numeric"}), n = text(x.title, {maxlength: 100, placeholder: "Chapter name", "aria-label": "Chapter name"}); const r = el("div", {class: "chapter"}, t, n, iconButton("Remove chapter", "close", () => { r.remove(); f.dataset.dirty = ""; })); r.get = () => ({at: secs(t.value), title: n.value.trim(), raw: t.value.trim()}); return r; };
  (v.chapters || []).forEach((x) => chap.append(line(x)));
  const f = el("form", {class: "ui-form wide-form", oninput: () => { f.dataset.dirty = ""; }, onsubmit: working(async () => {
    const chapters = [...chap.children].map((r) => r.get()).filter((x) => x.raw || x.title);
    const bad = chapters.find((x) => !Number.isFinite(x.at) || !x.title);
    if (bad) throw new Error("Each chapter needs a time like 1:30 and a name.");
    const args = {video: v.id, title: title.value.trim(), description: desc.value, visibility: vis.value, tags: tags.value.split(",").map((x) => x.trim()).filter(Boolean), category: cat.value, language: lang.value, licence: lic.value, sensitive: sens.value.trim(), no_download: !down.input.checked, comments: com.value, pinned: pin.input.checked, chapters: chapters.map(({at, title}) => ({at, title})).sort((a, b) => a.at - b.at)};
    if (at.value) args.publish_at = fromLocal(at.value); else if (v.publish_at) args.clear_schedule = true;
    await act("video.update", args);
    delete f.dataset.dirty;
    say(v.visibility !== vis.value && vis.value === "private" ? "Saved. It's off your public pages now." : "Saved.");
    go("#/video/" + v.id);
  })}, el("div", {class: "cols"}, el("div", {class: "ui-form"}, field("Title", title), field("Description", desc), field("Tags", tags, "Up to 10, with commas between them."),
    el("fieldset", {class: "ui-field"}, el("legend", {class: "ui-label", text: "Chapters"}), chap, el("p", {class: "ui-hint", text: own ? "" : "None set here. Times in the description, like “1:30 The joint”, already work as chapters."}), el("div", {class: "ui-actions"}, button("Add a chapter", () => { chap.append(line({at: pl?.video.currentTime || (chap.children.length ? undefined : 0)})); f.dataset.dirty = ""; chap.lastChild.querySelectorAll("input")[1].focus(); }, {size: "sm", ico: "plus"})))),
    el("div", {class: "ui-form"}, field("Who can see it", vis), field("Publish later", at, v.publish_at ? "" : "Leave empty to publish now."), field("Category", cat), field("Language", lang), field("Licence", lic), field("Comments", com), field("Sensitive content warning", sens, "Covers the video until people choose to see it. Leave empty for none."), down, pin)),
  el("div", {class: "savebar"}, button("Save", null, {variant: "primary", attrs: {type: "submit"}})));
  return f;
}

async function captions(v) {
  const m = v.captions?.length ? await req(`/preview/${v.id}/manifest.json`).catch(() => null) : null, path = (l) => (m?.captions || []).find((c) => c.lang === l)?.path || "";
  const list = el("ul", {class: "ui-media-list"}, (v.captions || []).map((c) => el("li", {class: "ui-media-row"}, el("span", {class: "ui-media-text"}, el("span", {class: "ui-media-title", text: c.label || langName(c.lang)}), el("span", {class: "ui-media-sub", text: langName(c.lang)})), button("Edit", async () => editor(c, await fetch(`/preview/${v.id}/${path(c.lang)}`, {credentials: "same-origin"}).then((r) => (r.ok ? r.text() : ""))), {size: "sm"}),
    button("Remove", async () => { if (await confirm(`Remove the ${c.label || langName(c.lang)} captions?`, "", "Remove")) { try { await act("video.caption", {video: v.id, lang: c.lang, text: ""}); say("Removed."); go(`#/video/${v.id}/captions`); } catch (e) { fail(e); } } }, {size: "sm", variant: "quiet"}))));
  const f = file(".vtt,.srt,text/vtt", {required: true}), lang = select(langOptions(v.language, "Choose a language"), v.language || "", {required: true}), label = text("", {maxlength: 40, placeholder: "English"});
  const save = async (lang, label, body) => { await req(`/api/caption/${v.id}?lang=${encodeURIComponent(lang)}&label=${encodeURIComponent(label || langName(lang))}`, {method: "POST", body}); say("Captions saved."); go(`#/video/${v.id}/captions`); };
  function editor(c, vtt) {
    const t = area(vtt || "WEBVTT\n\n00:00:00.000 --> 00:00:04.000\n", {rows: 14, class: "ui-textarea mono", spellcheck: "true"});
    const l = select(langOptions(c?.lang, "Choose a language"), c?.lang || v.language || "", {disabled: !!c, required: true});
    const d = dialog(c ? "Edit captions" : "Write captions", el("form", {id: "cap-ed", class: "ui-form", onsubmit: async (e) => { e.preventDefault(); try { await save(l.value, c?.label, t.value); d.close(); } catch (err) { fail(err); } }}, field("Language", l), field("Captions", t, "One block for each caption: start --> end, then the words, then an empty line.")), {actions: [button("Save", null, {variant: "primary", attrs: {type: "submit", form: "cap-ed"}})], wide: true, guard: true});
  }
  return el("div", {class: "ui-stack narrow", "data-gap": "lg"}, v.captions?.length ? list : el("p", {class: "ui-muted", text: "No captions yet. They help people who can't hear the video, watch without sound or are learning the language, and they fill the searchable transcript."}),
    card("Add captions", el("form", {class: "ui-form", onsubmit: working(async () => { await save(lang.value, label.value.trim(), f.files[0]); })}, field("WebVTT or SRT file", f), field("Language", lang), field("Name in the menu (optional)", label), el("div", {class: "ui-actions"}, button("Add", null, {variant: "primary", attrs: {type: "submit"}}), button("Write them here", () => editor(null, ""), {variant: "outline"})))));
}

async function edit(v, pl) {
  const img = file("image/jpeg,image/png,image/webp");
  img.addEventListener("change", async () => { if (!img.files[0]) return; try { await req("/api/thumb/" + v.id, {method: "POST", body: img.files[0]}); say("Picture changed."); go(`#/video/${v.id}/edit`); } catch (e) { fail(e); } });
  const a = text("0:00", {inputmode: "numeric"}), b = text(clock(v.duration), {inputmode: "numeric"});
  const here = (i) => button("Use the player's time", () => { i.value = clock(pl.video.currentTime || pl.start || 0); }, {size: "sm", variant: "quiet"});
  return el("div", {class: "ui-stack narrow", "data-gap": "lg"}, card("Picture", el("p", {class: "ui-muted", text: "Shown wherever the video is listed. Pause the player on a good moment, or use your own picture."}), el("div", {class: "ui-actions"}, button("Use this moment", working(async () => { await act("video.thumbnail", {video: v.id, at: pl.video.currentTime || 0}); say("Picture changed."); go(`#/video/${v.id}/edit`); }), {ico: "check"})), field("Or a picture file", img)),
    card("Cut the start or end", v.working ? el("p", {text: "A new version is being made. You can cut again when it's done."}) : [el("p", {class: "ui-muted", text: S.settings.keep_originals ? "Your original upload is kept, so you can undo a cut later by choosing other times." : "The parts you cut are gone for good, because this node doesn't keep original uploads. You can turn that on in This node, under Safekeeping."}), el("form", {class: "ui-form", onsubmit: working(async () => {
      const s = secs(a.value), t = secs(b.value);
      if (!Number.isFinite(s) || !Number.isFinite(t) || t <= s) throw new Error("Give a start and a later end, like 0:05 and 2:30.");
      if (!(await confirm("Make the cut?", `Keeps ${clock(s)} to ${clock(t)}. The link, comments and plays stay, and the old version plays until the new one is ready.`, "Cut", "default"))) return;
      await act("video.trim", {video: v.id, start: s, end: t});
      say("Cutting. You can leave this page.");
      go(`#/video/${v.id}/edit`);
    })}, el("div", {class: "cols two"}, el("div", {}, field("Start", a), here(a)), el("div", {}, field("End", b), here(b))), el("div", {class: "ui-actions"}, button("Cut", null, {variant: "primary", ico: "scissors", attrs: {type: "submit"}})))]));
}

async function reach(v) {
  const day = (k) => Object.fromEntries(Object.entries(v.daily || {}).map(([d, x]) => [d, x[k]]));
  const mirrors = await act("channel.availability", {channel: v.channel}).catch(() => []);
  const others = mirrors.filter((m) => !m.self);
  return el("div", {class: "ui-stack narrow", "data-gap": "lg"}, card("Plays", bars(day("plays"), {label: "plays"}), el("p", {class: "ui-hint", text: `${plural(v.views, "play")} from this node since it was published. Mirrors count their own. Nothing about who watched is kept.`})), card("Data sent", bars(day("bytes"), {label: "sent", format: bytes}), el("p", {class: "ui-hint", text: `${bytes(v.egress_bytes)} in all. One full play at the best quality is about ${bytes(v.bytes * 0.55)}.`})),
    card("Where it can play", el("p", {text: others.length ? `This node, and ${plural(others.filter((m) => m.ok).length, "mirror")} that answered just now.` : "Only this node. If this computer is off or its connection is full, the video waits. A friend's node can keep a copy."}), linkButton("See the channel's mirrors", `#/channel/${v.channel}/mirrors`)));
}
