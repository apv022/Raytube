// The watch page: player, details, chapters and transcript, comments, the queue and what is next.
import {el, add, icon, api, button, iconButton, dur, ago, when, plural, bytes, LABELS, LICENCES, langName, linked, say, fail, copy, cleanBase, mediaURL, watchPath, dialog, credentials, inSol, HTTPError} from "./lib.js";
import * as lib from "./library.js";
import {followButton, avatar, videoRow, listDialog, fromRef, refOf, hiddenByViewer, empty} from "./cards.js";
import {getVideo, getNode, getPlaylist, sources, getManifest, node} from "./data.js";
import {Player} from "./player.js";
import {shuffle} from "./views.js";
import {shareDialog, reportDialog} from "./share.js";
import {send} from "./names.js";
import {choose} from "../ui/js/choice.js";

const seconds = (t) => { // "90", "1m30s", "1:30"
  if (!t) return 0;
  if (/^\d+(\.\d+)?$/.test(t)) return Number(t);
  if (/^\d+(:\d{1,2}){1,2}$/.test(t)) return t.split(":").reduce((a, x) => a * 60 + Number(x), 0);
  const m = /^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$/.exec(t);
  return m ? (m[1] || 0) * 3600 + (m[2] || 0) * 60 + Number(m[3] || 0) : 0;
};

// queueFor finds the list a video is being played from: the viewer's own or a channel's.
async function queueFor(q, ch, vid) {
  const list = q.get("list");
  if (!list) return null;
  let title = "", items = [], href = "";
  if (list === "later") { title = "Watch later"; items = lib.laterList().map(fromRef); href = "/watch-later"; }
  else if (list.startsWith("my-")) { const l = lib.get("lists", list.slice(3)); if (!l) return null; title = l.name; items = l.videos.map(fromRef); href = "/library/" + list.slice(3); }
  else { try { const p = await getPlaylist(ch, list); title = p.playlist.title; items = p.videos; href = `/p/${ch}/${list}`; } catch { return null; } }
  const mix = q.get("mix");
  if (mix) items = shuffle(items, Number(mix) || 0);
  const at = items.findIndex((l) => l.channel === ch && l.id === vid), tail = "?list=" + encodeURIComponent(list) + (mix ? "&mix=" + encodeURIComponent(mix) : "");
  return at < 0 ? null : {title, items, at, href, link: (l) => watchPath(l.channel, l.id) + tail};
}

export async function watch([ch, vid], q, ctx) {
  const [d] = await Promise.all([getVideo(ch, vid), getNode()]);
  const RT = window.RT, p = d.profile, ref = {ch, id: vid, title: d.title, name: p.name, dur: d.duration, av: !!p.avatar, base: d.remote || (d.here ? "" : cleanBase(d.endpoints[0]))};
  const queue = await queueFor(q, ch, vid);
  const related = (d.related || []).filter((l) => !hiddenByViewer(l));
  const next = queue ? queue.items[queue.at + 1] : null;
  const nextUp = next ? {l: next, href: queue.link(next)} : !queue && related[0] ? {l: related[0], href: watchPath(related[0].channel, related[0].id)} : null;
  const goNext = () => nextUp && ctx.go(nextUp.href, {playing: true});
  const stage = el("div", {class: "stage"}), side = el("aside", {class: "side", "aria-label": "Up next"}), below = el("div", {class: "below"});
  const page = el("div", {class: "watch"}, stage, below, side);
  page.toggleAttribute("data-theater", lib.pref("theater"));
  let player = null, cancelNext = null;
  const seek = (t) => { player?.seekTo(t); player?.play(); stage.scrollIntoView({block: "nearest"}); };

  // --- player ---
  const chapters = d.chapters || [];
  const bases = sources(d), poster = bases.length ? mediaURL(bases[0], ch, vid, "thumb.jpg") : "";
  const srcLine = el("span", {class: "ui-media-sub src"});
  async function start(auto) {
    const t = seconds(q.get("t")), from = t || lib.resumeAt(ch, vid, d.duration);
    player = new Player({title: d.title, artist: p.name, poster: d.sensitive && lib.pref("sensitive") !== "show" && !auto ? "" : poster, chapters, duration: d.duration, RT, autostart: auto,
      onnext: nextUp ? goNext : null, onended: ended, onchapters: () => panel("chapters"),
      ontheater: () => { lib.setPref("theater", page.toggleAttribute("data-theater")); },
      onprogress: (t, len) => lib.progress(ref, t > len - 3 ? len : t),
      onsource: (b) => { srcLine.textContent = "Playing from " + (b ? b.replace(/^https?:\/\//, "") : inSol && d.own ? "your own node" : "this node"); },
      ontracks: () => {}, ontrack: () => drawTranscript()});
    RT.player = player;
    RT.video = player.video;
    stage.replaceChildren(player.root);
    if (from && !t) player.say(`Continuing at ${dur(from)}`, button("Start over", () => { player.seekTo(0); player.say(""); }, {size: "sm"}));
    if (from && !t) setTimeout(() => player && !player.stuck && player.msg.textContent.startsWith("Continuing") && player.say(""), 6000);
    const go = async (wait = 5) => {
      if (ctx.signal.aborted) return;
      try {
        if (!bases.length) throw new Error("No node is serving this video right now.");
        player.setVideo({ch, vid, manifest: await getManifest(d, bases), bases, start: from});
      } catch (e) {
        RT.state = "stuck";
        if (ctx.signal.aborted) return;
        player.say(e.message + " Trying again soon.", button("Try now", () => { clearTimeout(timer); go(wait); }, {size: "sm"}));
        const timer = setTimeout(() => go(Math.min(wait * 2, 60)), wait * 1000);
      }
    };
    go();
  }
  function ended() {
    if (!nextUp || !lib.pref("autoplay") || document.querySelector("dialog[open]")) return;
    let left = 6;
    const text = el("span", {text: ""}), box = el("div", {class: "p-next", role: "status"}, el("p", {class: "ui-eyebrow", text: "Up next"}), el("strong", {text: nextUp.l.title}), text, el("div", {class: "ui-actions"}, button("Cancel", () => cancelNext(), {size: "sm"}), button("Play now", goNext, {size: "sm", variant: "primary"})));
    const tick = () => { text.textContent = `Starts in ${left} s`; if (left-- <= 0) { cancelNext(); goNext(); } };
    const timer = setInterval(tick, 1000);
    cancelNext = () => { clearInterval(timer); box.remove(); cancelNext = null; };
    player.video.addEventListener("play", () => cancelNext?.(), {once: true});
    player.root.append(box);
    tick();
  }
  const auto = !!ctx.playing && lib.pref("startPlaying");
  if (d.sensitive && lib.pref("sensitive") !== "show" && !ctx.playing) {
    stage.append(el("div", {class: "player gate"}, icon("eye-off"), el("h2", {text: "The creator marked this as sensitive"}), typeof d.sensitive === "string" ? el("p", {text: d.sensitive}) : null, button("Show it", () => start(true), {variant: "primary"})));
  } else start(auto);

  // --- details ---
  const liked = button("Like", () => { const on = lib.toggleLike(ref); drawLike(on); say(on ? "Added to your liked videos. Only you see this." : "Removed from your liked videos."); }, {ico: "thumb"});
  const drawLike = (on) => { liked.setAttribute("aria-pressed", String(on)); liked.dataset.variant = on ? "tonal" : "outline"; };
  drawLike(!!lib.get("likes", lib.refKey(ch, vid)));
  const mp4 = () => { const b = bases[0]; return b === undefined ? "" : mediaURL(b, ch, vid, d.manifest?.mp4 || "video.mp4") + "?download"; };
  const desc = el("div", {class: "desc", "data-clamp": true});
  const facts = [d.category && [el("a", {href: "/search?category=" + d.category, text: LABELS[d.category] || d.category})], d.language && langName(d.language), d.licence && (LICENCES[d.licence] || d.licence), d.kind === "replay" && "Stream replay"].filter(Boolean);
  add(desc, [el("p", {class: "desc-top"}, [d.own && d.views != null && plural(d.views, "play"), el("time", {datetime: d.published, title: when(d.published), text: ago(d.published)}), d.unlisted && "Unlisted: only people with the link"].filter(Boolean).flatMap((x, i) => (i ? [" · ", x] : [x]))),
    d.description ? el("p", {class: "pre"}, linked(d.description, {onTime: seek, duration: d.duration})) : null,
    d.tags.length ? el("p", {class: "tags"}, d.tags.map((t) => el("a", {href: "/search?tag=" + encodeURIComponent(t), text: "#" + t}))) : null,
    facts.length ? el("p", {class: "ui-muted facts"}, facts.flatMap((x, i) => (i ? [" · ", x] : [x]))) : null]);
  const more = el("button", {class: "linklike desc-more", type: "button", "aria-expanded": "false", text: "Show more", onclick: () => { const open = !desc.toggleAttribute("data-clamp"); more.textContent = open ? "Show less" : "Show more"; more.setAttribute("aria-expanded", String(open)); }});
  const base = d.remote || (d.here || !d.endpoints.length ? "" : cleanBase(d.endpoints[0]));
  below.append(el("h1", {text: d.title}),
    el("div", {class: "w-row"}, el("div", {class: "w-who"}, el("a", {class: "w-ch", href: "/c/" + ch}, avatar(ch, p.name, !!p.avatar, base, "sm"), el("span", {}, el("strong", {text: p.name}), el("span", {class: "ui-muted", text: "@" + p.handle}))), d.own && inSol ? el("a", {class: "ui-button", "data-size": "sm", href: "/studio#/video/" + vid, text: "Edit"}) : followButton({id: ch, name: p.name, handle: p.handle, base: d.remote || (d.own ? "" : cleanBase(d.endpoints[0])), avatar: !!p.avatar})),
      el("div", {class: "w-act"}, liked, button("Share", () => shareDialog({title: d.title, path: watchPath(ch, vid), base: d.remote, time: player?.video.currentTime, embed: `/e/${ch}/${vid}`}), {variant: "outline", ico: "share"}),
        button("Save", async (e) => {
          const on = !!lib.get("later", lib.refKey(ch, vid)), v = await choose(e.currentTarget, {title: "Save", options: [{value: "later", label: on ? "Remove from Watch later" : "Watch later"}, {value: "list", label: "Add to a playlist…"}]});
          if (v === "later") say(lib.toggleLater(ref) ? "Added to Watch later." : "Removed from Watch later.");
          if (v === "list") listDialog(ref);
        }, {variant: "outline", ico: "bookmark"}),
        iconButton("More", "more", async (e) => {
          const v = await choose(e.currentTarget, {title: d.title, options: [!d.no_download && bases.length && {value: "get", label: "Download", hint: "MP4 · " + bytes(d.manifest?.files?.find((f) => f.path === d.manifest.mp4)?.size || d.bytes)}, chapters.length && {value: "chapters", label: "Chapters"}, player?.tracks.length && {value: "transcript", label: "Transcript"}, {value: "where", label: "Where this plays from"}, !d.own && !d.remote && {value: "report", label: "Report"}].filter(Boolean)});
          if (v === "get") { const a = el("a", {href: mp4(), download: ""}); page.append(a); a.click(); a.remove(); }
          if (v === "chapters" || v === "transcript") panel(v);
          if (v === "where") where();
          if (v === "report") reportDialog({kind: "video", channel: ch, video: vid, title: d.title});
        }, {class: "ui-button ui-icon-button", "data-variant": "outline"}))),
    el("div", {class: "w-desc"}, desc, more));
  ctx.after(() => { const p = desc.querySelector(".pre"); more.hidden = desc.children.length < 3 && (!p || p.scrollHeight <= p.clientHeight + 2); });
  below.append(el("button", {class: "w-src linklike", type: "button", onclick: where}, icon("server"), srcLine));
  function where() {
    const own = cleanBase(node?.node?.url), rows = [d.here && [d.own ? (inSol ? "Your node" : "This node, the creator's own") : "This node, as a mirror", own, ""], ...bases.filter(Boolean).map((b, i) => [cleanBase(d.endpoints[0]) === b ? "The creator's node" : "Another copy", b, b])].filter(Boolean);
    dialog("Where this plays from", [el("ul", {class: "links"}, rows.map(([t, u, b]) => el("li", {}, icon(player?.sources[player.at] === b ? "success" : "server"), el("span", {}, el("strong", {text: t}), el("br"), el("span", {class: "ui-muted", text: u || "No public address"}))))),
      el("p", {text: rows.length > 1 ? "If the one in use stops answering, the player moves to the next and carries on where it was." : "This is the only copy RayTube knows of. If that computer is off, the video waits for it. A mirror would keep it available."}),
      el("p", {class: "ui-hint", text: `Every piece is checked against the list the creator signed.${player?.bad ? " A changed copy was refused while you watched." : ""} All sizes together take ${bytes(d.bytes)} on each node that keeps them.`})]);
  }

  // --- chapters and transcript ---
  const panels = el("div");
  below.append(panels);
  function panel(which) {
    const open = panels.dataset.open === which;
    panels.dataset.open = open ? "" : which;
    panels.replaceChildren();
    if (open) return;
    const close = iconButton("Close", "close", () => panel(which));
    if (which === "chapters") panels.append(el("section", {class: "ui-card panel"}, el("div", {class: "panel-head"}, el("h2", {text: "Chapters"}), close), el("ol", {class: "cues"}, chapters.map((c) => el("li", {}, el("button", {type: "button", onclick: () => seek(c.at)}, el("span", {class: "t", text: dur(c.at)}), c.title))))));
    else { panels.append(el("section", {class: "ui-card panel"}, el("div", {class: "panel-head"}, el("h2", {text: "Transcript"}), player.tracks.length > 1 ? el("select", {class: "ui-select", "aria-label": "Transcript language", onchange: (e) => read(player.tracks[e.target.value])}, player.tracks.map((t, i) => el("option", {value: i, text: t.label, selected: t === player.track}))) : null, close), el("input", {class: "ui-input", type: "search", placeholder: "Find in transcript", "aria-label": "Find in transcript", oninput: drawTranscript}), el("ol", {class: "cues", id: "transcript"}))); read(player.track || player.tracks[0]); }
    panels.scrollIntoView({block: "nearest", behavior: "smooth"});
  }
  // read opens a language's words for the transcript, without changing the captions on the video.
  let reading = null;
  function read(t) { if (reading && reading !== player.track) reading.track.mode = "disabled"; reading = t; if (t && t.track.mode === "disabled") t.track.mode = "hidden"; drawTranscript(); }
  function drawTranscript() {
    const box = panels.querySelector("#transcript");
    if (!box) return;
    const find = panels.querySelector("input").value.trim().toLowerCase(), cues = [...(reading?.track.cues || [])].map((c) => [c.startTime, (c.getCueAsHTML?.().textContent || c.text).replace(/\s+/g, " ")]).filter(([, t]) => t.toLowerCase().includes(find));
    box.replaceChildren(...(cues.length ? cues.map(([t, s]) => el("li", {}, el("button", {type: "button", onclick: () => seek(t)}, el("span", {class: "t", text: dur(t)}), s))) : [el("li", {class: "ui-muted", text: find ? "No match." : "Loading…"})]));
  }

  // --- side: queue, then what's next ---
  if (queue) {
    const ol = el("ol", {class: "ui-media-list"}, queue.items.map((l, i) => videoRow(l, {num: i + 1, href: queue.link(l), current: i === queue.at, sub: l.channel_name})));
    side.append(el("section", {class: "ui-card queue"}, el("div", {class: "panel-head"}, el("div", {}, el("h2", {}, el("a", {href: queue.href, text: queue.title})), el("p", {class: "ui-muted", text: `${queue.at + 1} of ${queue.items.length}`}))), ol));
    ctx.after(() => { const cur = ol.querySelector("[aria-current]"); if (cur) ol.scrollTop = cur.offsetTop - ol.offsetTop - 60; });
  }
  if (related.length) side.append(el("section", {}, el("div", {class: "side-head"}, el("h2", {text: "Up next"}), queue ? null : el("label", {class: "auto"}, "Autoplay", el("input", {class: "ui-switch", type: "checkbox", role: "switch", checked: lib.pref("autoplay"), onchange: (e) => lib.setPref("autoplay", e.target.checked)}))), el("ul", {class: "ui-media-list"}, related.map((l) => videoRow(l)))));

  if (!d.no_comments) below.append(comments(d, ctx, seek)); else below.append(el("p", {class: "ui-muted", text: "Comments are off for this video."}));
  return {title: d.title, node: page, wide: true, destroy: () => { cancelNext?.(); player?.destroy(); }};
}

// --- comments ---
// They live on the creator's node. A mirror's page shows them from there, and sends people there
// to write, since a browser may not post across nodes.
function comments(d, ctx, seek) {
  const home = d.own ? "" : cleanBase(d.endpoints[0]), root = home + `/comments/${d.channel}/${d.id}`;
  const list = el("ol", {class: "comments"}), head = el("h2", {text: "Comments"}), box = el("section", {class: "comment-box", "aria-label": "Comments"}, head);
  const get = async (before) => { const r = await fetch(root + (before ? "?before=" + before : ""), {credentials: home ? "omit" : credentials, signal: ctx.signal}); if (!r.ok) throw new Error(); return r.json(); };
  const form = (parent, done) => {
    const t = el("textarea", {class: "ui-textarea", rows: 1, maxlength: 2000, placeholder: parent ? "Write a reply" : "Add a comment", "aria-label": parent ? "Reply" : "Comment", oninput: () => { t.style.setProperty("block-size", "auto"); t.style.setProperty("block-size", t.scrollHeight + 2 + "px"); acts.hidden = !t.value.trim() && !parent; }});
    const go = button(parent ? "Reply" : "Comment", null, {variant: "primary", size: "sm", attrs: {type: "submit"}});
    const acts = el("div", {class: "ui-actions"}, button("Cancel", () => { t.value = ""; acts.hidden = !parent; done?.(null); }, {size: "sm", variant: "quiet"}), go);
    acts.hidden = !parent;
    return el("form", {class: "comment-form", onsubmit: async (e) => {
      e.preventDefault();
      if (!t.value.trim()) return;
      go.disabled = true;
      try {
        const x = await send(root, {text: t.value, parent: parent || 0});
        if (x) { t.value = ""; t.style.removeProperty("block-size"); acts.hidden = true; x.held ? say(`Sent. The creator checks it first, because ${x.held.replace(/^the creator approves comments first$/, "they approve every comment")}.`) : done?.(x); }
      } catch (err) { fail(err); }
      go.disabled = false;
    }}, t, acts);
  };
  const item = (c, reply) => {
    const slot = el("div"), li = el("li", {class: "comment", "data-role": c.role}, el("div", {class: "c-body"}, el("p", {class: "c-head"}, el("strong", {text: c.role === "creator" ? d.profile.name : c.handle}), c.role === "creator" ? el("span", {class: "ui-badge", text: "Creator"}) : null, c.pinned ? el("span", {class: "ui-badge"}, icon("pin"), "Pinned") : null, el("time", {class: "ui-muted", datetime: c.at, title: new Date(c.at).toLocaleString(), text: ago(c.at)})),
      el("p", {class: "pre"}, linked(c.text, {onTime: seek, duration: d.duration})),
      home ? null : el("div", {class: "c-act"}, reply ? null : el("button", {class: "linklike", type: "button", text: "Reply", onclick: () => slot.replaceChildren(form(c.seq, (x) => { slot.replaceChildren(); if (x) kids.append(item(x, true)); }))}), c.role === "creator" ? null : el("button", {class: "linklike", type: "button", text: "Report", onclick: async (e) => { const v = await choose(e.currentTarget, {title: "Report this comment", options: [{value: "spam", label: "Spam"}, {value: "hateful", label: "Hateful or abusive"}, {value: "privacy", label: "Private information"}, {value: "other", label: "Something else"}]}); if (v) try { if (await send(root + "/report", {seq: c.seq, reason: v})) say("Reported to the creator."); } catch (err) { fail(err); } }})), slot));
    const kids = el("ol", {class: "comments"});
    if (!reply) { (c.replies || []).forEach((r) => kids.append(item(r, true))); li.append(kids); }
    return li;
  };
  const load = async (before) => {
    try {
      const r = await get(before);
      if (r.policy === "off") return box.replaceChildren(el("p", {class: "ui-muted", text: "Comments are off for this video."}));
      if (!before) {
        head.textContent = r.total ? plural(r.total, "comment") : "Comments";
        box.append(home ? el("p", {class: "ui-muted"}, "Comments live on the creator's node. ", el("a", {href: home + watchPath(d.channel, d.id), rel: "noopener", text: "Open it there to write one"}), ".") : form(0, (x) => x && list.prepend(item(x))), list);
        if (r.policy === "held") box.append(el("p", {class: "ui-hint", text: "The creator approves comments before they show."}));
      }
      r.comments.forEach((c) => list.append(item(c)));
      if (!before && r.comments.length > 2) list.after(button("Show all comments", () => { box.dataset.all = ""; }, {variant: "outline", attrs: {class: "ui-button c-all"}}));
      if (r.more) { const b = button("More comments", () => { b.remove(); load(r.comments.at(-1).seq); }, {variant: "outline"}); list.after(b); }
    } catch { if (!ctx.signal.aborted) box.append(el("p", {class: "ui-muted", text: home ? "The creator's node isn't answering, so its comments can't be shown." : "Comments couldn't be loaded."})); }
  };
  load();
  return box;
}
