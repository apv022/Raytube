// Network: channels and nodes this one follows, the copies it keeps for others, and finding more.
import {el, act, S, refresh, icon, button, iconButton, dialog, bytes, ago, plural, say, fail, go, head, card, empty, field, text, area, select, check, status, note, confirm, working, linkButton, row, group, toggleRow} from "./common.js";
import {choose} from "../ui/js/choice.js";

export async function network() {
  const box = el("div", {class: "ui-stack", "data-gap": "lg"});
  const draw = async () => {
    const [rs, ns] = await Promise.all([act("remotes"), act("nodes")]), mine = rs.filter((r) => r.follow || r.mirror), idx = rs.filter((r) => !r.follow && !r.mirror);
    const mir = mine.filter((r) => r.mirror), kept = mir.reduce((a, r) => a + r.bytes, 0), sent = rs.reduce((a, r) => a + (r.served || 0), 0);
    box.replaceChildren(...[
      mir.length ? card("Your mirrors", el("p", {text: `You keep ${bytes(kept)} of copies for ${plural(mir.length, "channel")}, and have sent ${bytes(sent)} of them to viewers. The limit is ${bytes(S.settings.mirror_max_bytes)}.`}), el("progress", {class: "ui-progress", max: S.settings.mirror_max_bytes || 1, value: kept, "aria-label": "Mirror space used"})) : null,
      ns.length ? el("section", {class: "ui-stack"}, el("h2", {text: "Nodes"}), el("ul", {class: "ui-media-list"}, ns.map((n) => el("li", {class: "ui-media-row"}, icon("server"), el("span", {class: "ui-media-text"}, el("span", {class: "ui-media-title", text: n.name || n.url}), el("span", {class: "ui-media-sub", text: `${n.url} · ${n.last_error ? "No answer: " + n.last_error : "checked " + ago(n.last_sync)}${n.mirror ? " · keeping copies" : ""}`})), button("Unfollow", async () => { const v = await askUnfollow(n); if (v !== null) act("node.unfollow", {url: n.url, keep_channels: v}).then(draw, fail); }, {size: "sm", variant: "quiet"}))))) : null,
      mine.length ? el("section", {class: "ui-stack"}, el("h2", {text: "Channels"}), el("ul", {class: "ui-media-list"}, mine.map(item))) : empty("node", "Your node follows nobody yet", "Follow a channel and its videos show in your home and search. Keep copies, and your node plays them when the creator's is off."),
      idx.length ? el("details", {class: "ui-disclosure"}, el("summary", {text: `${plural(idx.length, "more channel")} from the lists you read`}), el("ul", {class: "ui-media-list"}, idx.map(item))) : null].filter(Boolean));
  };
  const item = (r) => el("li", {class: "ui-media-row", "data-remote": r.channel}, el("a", {class: "ui-media-main", href: "/c/" + r.channel}, el("span", {class: "ui-media-text"}, el("span", {class: "ui-media-title", text: r.name || r.channel}), el("span", {class: "ui-media-sub"}, r.closed ? status("neutral", "Closed by its creator") : r.last_error ? status("warning", "Last check failed") : r.mirror ? status("success", `${plural(r.copies, "copy", "copies")}, ${bytes(r.bytes)}`) : status("neutral", r.follow ? "Following" : "Listed"), ` ${r.last_error || (r.last_sync ? "checked " + ago(r.last_sync) : "not checked yet")}${r.skipped ? ` · ${plural(r.skipped, "video")} didn't fit` : ""}`))),
    iconButton("Options for " + (r.name || "channel"), "more", async (e) => {
      const v = await choose(e.currentTarget, {title: r.name || r.channel, options: [!r.follow && {value: "follow", label: "Follow"}, !r.mirror && {value: "mirror", label: "Keep copies"}, r.mirror && {value: "check", label: "Check the copies", hint: "Reads every file and fetches damaged ones again"}, r.mirror && !r.offer && {value: "offer", label: "Tell the creator", hint: "Offers your node as a mirror"}, r.mirror && {value: "stop", label: "Stop keeping copies"}, {value: "un", label: "Unfollow"}, {value: "block", label: "Block on this node…"}].filter(Boolean)});
      try {
        if (v === "follow") await act("follow", {ref: r.sources[0] + "/c/" + r.channel});
        if (v === "mirror") return mirrorDialog(r.sources[0] + "/c/" + r.channel, r.name, draw);
        if (v === "offer") { await act("follow", {ref: r.sources[0] + "/c/" + r.channel, mirror: true, max_bytes: r.max_bytes, offer: true}); say("Offered. The creator decides."); }
        if (v === "check") { say("Checking every file."); const x = await act("mirror.check", {channel: r.channel}); say(x.replaced ? `${plural(x.replaced, "video")} had damaged files and are being fetched again.` : "All copies are good."); }
        if (v === "stop" && await confirm("Stop keeping copies?", `${bytes(r.bytes)} is freed. You keep following.`, "Stop")) await act("unfollow", {channel: r.channel, keep_follow: true});
        if (v === "un" && await confirm(`Unfollow ${r.name || "this channel"}?`, r.mirror ? "The copies are deleted too." : "", "Unfollow")) await act("unfollow", {channel: r.channel});
        if (v === "block" && await confirm(`Block ${r.name || "this channel"}?`, "It isn't listed, fetched or served here any more, and its copies are deleted.", "Block")) await act("block", {channel: r.channel});
        draw();
      } catch (err) { fail(err); }
    }));
  await draw();
  const link = text("", {required: true, placeholder: "http://….onion or https://…/c/rt1…", autocomplete: "off", "aria-label": "Address"});
  const peers = area((S.settings.index_peers || []).join("\n"), {rows: 3, class: "ui-textarea mono", spellcheck: "false"});
  return {node: [head("Network"), card("Follow someone", el("p", {class: "ui-muted", text: "Paste a channel's follow link, or a node's address to see everything it hosts."}), el("form", {class: "ui-input-group", onsubmit: working(async () => { const x = link.value.trim(); if (/rt1[a-z2-7]{52}/.test(x)) followDialog(x, draw); else await nodeDialog(x, draw); })}, link, el("button", {class: "ui-button", "data-variant": "primary", type: "submit", text: "Look"}))), box,
    group("What others see of this", toggleRow("Say which nodes I follow", "Visitors can go from your node to those, and find more. Your own library is never shown.", !!S.settings.share_peers, async (v) => { S.settings = await act("settings.update", {share_peers: v}); }), toggleRow("Serve a list of channels", "Other nodes can put the channels you host, and the ones you follow that agreed to it, in their search.", !!S.settings.serve_index, async (v) => { S.settings = await act("settings.update", {serve_index: v}); })),
    card("Lists to read", el("p", {class: "ui-muted", text: "Channels from these nodes' lists show in your search without being followed. There is no main list: choose nodes whose taste you like."}), el("form", {class: "ui-form", onsubmit: working(async () => { S.settings = await act("settings.update", {index_peers: peers.value.split(/\s+/).filter(Boolean)}); const x = await act("index.refresh"); say("Saved and read."); draw(); })}, field("Node addresses, one a line", peers), el("div", {class: "ui-actions"}, button("Save and read them", null, {attrs: {type: "submit"}}))))], refresh: draw, on: ["remote"]};
}
async function askUnfollow(n) {
  const v = await choose(document.activeElement, {title: "Unfollow " + (n.name || n.url), options: [{value: false, label: "Its channels too"}, {value: true, label: "Keep following its channels"}]});
  return v;
}
const terms = () => { const keep = check("Keep copies and serve them", false, "Your node plays the videos when the creator's is off or busy. It uses your disk and your upload."), offer = check("Tell the creator", true, "Offers your node as a mirror, with its public address. The creator decides."), gb = text("", {type: "number", min: 0.1, step: 0.1, inputmode: "decimal", placeholder: "No own limit"}); const more = el("div", {class: "ui-stack", "data-gap": "sm", hidden: true}, field("Space for this, in GB (optional)", gb, `All mirrors together stay under ${bytes(S.settings.mirror_max_bytes)}.`), S.settings.public_url ? offer : null); keep.input.addEventListener("change", () => { more.hidden = !keep.input.checked; }); return {nodes: [keep, more], keep, args: () => (keep.input.checked ? {mirror: true, offer: !!S.settings.public_url && offer.input.checked, ...(gb.value ? {max_bytes: Math.round(gb.value * 1e9)} : {})} : {})}; };
function followDialog(ref, draw) {
  const t = terms(), b = button("Follow", null, {variant: "primary", attrs: {type: "submit", form: "fol"}});
  const d = dialog("Follow a channel", el("form", {id: "fol", class: "ui-form", onsubmit: async (e) => { e.preventDefault(); b.disabled = true; b.setAttribute("aria-busy", "true"); try { const r = await act("follow", {ref, ...t.args()}); d.close(); say(`Following ${r.name || "the channel"}.`); draw(); } catch (err) { fail(err); } b.disabled = false; b.removeAttribute("aria-busy"); }}, el("p", {class: "id"}, el("code", {text: ref})), t.nodes), {actions: [b]});
}
function mirrorDialog(ref, name, draw) { followDialog(ref, draw); const c = document.querySelector("#fol input[type=checkbox]"); c.checked = true; c.dispatchEvent(new Event("change")); }
async function nodeDialog(url, draw) {
  const n = await act("discover", {url}), t = terms();
  const all = button("Follow the whole node", async () => { all.disabled = true; try { await act("node.follow", {url: n.url || url, mirror: t.keep.input.checked}); d.close(); say(`Following ${n.name}. New channels there are added by themselves.`); draw(); } catch (e) { fail(e); } all.disabled = false; }, {variant: "primary"});
  const d = dialog(n.name || "Node", [n.about ? el("p", {text: n.about}) : null, n.channels.length ? el("ul", {class: "ui-media-list"}, n.channels.map((c) => el("li", {class: "ui-media-row"}, el("span", {class: "ui-media-text"}, el("span", {class: "ui-media-title", text: c.name}), el("span", {class: "ui-media-sub", text: `@${c.handle} · ${plural(c.videos, "video")}`})), c.followed ? status("success", "Following") : button("Follow", (e) => { const b = e.currentTarget; b.disabled = true; act("follow", {ref: `${n.url || url}/c/${c.channel}`, ...t.args()}).then(() => { b.replaceWith(status("success", "Following")); draw(); }, (x) => { b.disabled = false; fail(x); }); }, {size: "sm"})))) : el("p", {text: "It has no public channels yet."}), t.nodes,
    n.peers?.length ? el("section", {class: "ui-stack"}, el("h3", {text: "Nodes it follows"}), el("ul", {class: "links"}, n.peers.map((p) => el("li", {}, icon("node"), button(p.name || p.url, () => { d.close(); nodeDialog(p.url, draw).catch(fail); }, {size: "sm", variant: "quiet"}))))) : null], {actions: [all]});
}
