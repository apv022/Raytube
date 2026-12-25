// Channels: profile, playlists, mirrors, comments policy, moving and closing.
import {el, act, req, S, refresh, icon, button, iconButton, dialog, bytes, dur, ago, plural, say, fail, copy, go, head, card, empty, field, text, area, select, check, file, status, note, row, group, toggleRow, confirm, working, channelOf, publicBase, thumbOf, linkButton, stamp, POLICY} from "./common.js";
import {choose} from "../ui/js/choice.js";

const art = (c, kind, size) => { const e = el("span", {class: "ui-art", "data-shape": "round", "data-size": size}, el("b", {text: c.name.slice(0, 1).toUpperCase()})); if (c[kind]) e.append(el("img", {src: `/c/${c.id}/art/${kind}.jpg?${c[kind].sha256.slice(0, 8)}`, alt: ""})); return e; };
export const slug = (s) => s.normalize("NFKD").toLowerCase().replace(/[^a-z0-9]+/g, "_").replace(/^_+|_+$/g, "").slice(0, 30);

export function channelForm(done, label = "Make channel") {
  let own = false;
  const name = text("", {placeholder: "Name", maxlength: 80, required: true}), handle = text("", {placeholder: "handle", maxlength: 30, pattern: "[a-z0-9_]{2,30}", title: "2 to 30 lowercase letters, digits or _", required: true, autocapitalize: "none", spellcheck: "false", oninput: () => { own = true; }}), about = area("", {maxlength: 2000, rows: 3});
  name.addEventListener("input", () => { if (!own) handle.value = slug(name.value); });
  return el("form", {class: "ui-form", onsubmit: working(async () => { const c = await act("channel.create", {handle: handle.value, name: name.value.trim(), description: about.value.trim()}); await refresh(); done(c); })}, field("Channel name", name), field("Handle", handle, "Short name in links on this node: letters a to z, digits and _."), field("About (optional)", about), el("div", {class: "ui-actions"}, button(label, null, {variant: "primary", attrs: {type: "submit"}})));
}
export async function channels() {
  const f = file(".gz,.tgz,application/gzip", {class: "", hidden: true, onchange: async () => { if (!f.files[0]) return; say("Bringing the channel in. Large ones take a while."); try { const c = await req("/api/import", {method: "POST", body: f.files[0]}); await refresh(); say(`${c.name} lives here now.`); go("#/channel/" + c.id); } catch (e) { fail(e); } f.value = ""; }});
  const list = el("ul", {class: "ui-media-list"}, S.channels.map((c) => el("li", {class: "ui-media-row"}, el("a", {class: "ui-media-main", href: "#/channel/" + c.id}, art(c, "avatar", "sm"), el("span", {class: "ui-media-text"}, el("span", {class: "ui-media-title", text: c.name}), el("span", {class: "ui-media-sub", text: `@${c.handle} · ${bytes(c.used_bytes)}`}), c.offers?.length ? status("info", plural(c.offers.length, "mirror offer")) : null)), icon("chevron-end"))));
  return {node: [head("Channels", button("Bring in a moved channel", () => f.click(), {variant: "outline", ico: "download"})), f, S.channels.length ? list : null,
    el("div", {class: "narrow"}, card(S.channels.length ? "Another channel" : "Make your channel", el("p", {class: "ui-muted", text: "The channel is a key made on this computer. Only its holder can publish to it, and it can move to another computer without losing followers. It isn't linked to your Sol profile."}), channelForm((c) => { say("Channel made."); go("#/channel/" + c.id); })))]};
}

export async function channel([id, tab = "profile"]) {
  const c = channelOf(id);
  if (!c) return {node: empty("user", "That channel isn't here", "", linkButton("Channels", "#/channels"))};
  const url = publicBase() ? `${publicBase()}/c/${c.id}` : "", tabs = [["profile", "Profile"], ["playlists", "Playlists"], ["mirrors", "Mirrors"], ["rules", "Comments"], ["move", "Move or close"]];
  const page = await ({profile, playlists, mirrors, rules, move}[tab] || profile)(c);
  return {node: [el("a", {class: "back", href: "#/channels"}, icon("arrow-start"), "Channels"), el("div", {class: "ch-top"}, art(c, "avatar", "md"), el("div", {}, el("h1", {text: c.name}), el("p", {class: "ui-muted", text: "@" + c.handle}))),
    el("div", {class: "ui-actions"}, linkButton("See the page", "/c/" + c.id, {ico: "play"}), url ? button("Copy follow link", () => copy(url, "Follow link copied."), {ico: "link"}) : linkButton("Get a public address", "#/reach", {ico: "globe"})),
    el("nav", {class: "ui-tablinks", "aria-label": "Channel"}, tabs.map(([k, t]) => el("a", {href: `#/channel/${id}/${k}`, "aria-current": k === tab ? "page" : null, text: t + (k === "mirrors" && c.offers?.length ? ` (${c.offers.length})` : "")}))), page]};
}
const save = async (c, args, t = "Saved.") => { await act("channel.update", {channel: c.id, ...args}); await refresh(); say(t); };

async function profile(c) {
  const picture = (kind, label, hint) => {
    const f = file("image/jpeg,image/png,image/webp", {hidden: true, onchange: async () => { if (!f.files[0]) return; try { await req(`/api/art/${c.id}/${kind}`, {method: "POST", body: f.files[0]}); await refresh(); say("Picture changed."); go(`#/channel/${c.id}`); } catch (e) { fail(e); } f.value = ""; }});
    return row(label, hint, el("span", {class: "ui-actions"}, f, c[kind] ? button("Remove", async () => { try { await act("channel.remove_art", {channel: c.id, kind}); await refresh(); go(`#/channel/${c.id}`); } catch (e) { fail(e); } }, {size: "sm", variant: "quiet"}) : null, button(c[kind] ? "Change" : "Choose", () => f.click(), {size: "sm"})));
  };
  const name = text(c.name, {maxlength: 80, required: true}), about = area(c.description, {maxlength: 2000}), sup = area(c.support, {maxlength: 1000, rows: 3, placeholder: "How people can support you: a page, an address, a thank-you."}), links = el("div", {class: "chapters"});
  const line = (l = {}) => { const a = text(l.label, {maxlength: 60, placeholder: "Label", "aria-label": "Label"}), b = text(l.url, {type: "url", placeholder: "https://…", "aria-label": "Address"}), r = el("div", {class: "chapter link"}, a, b, iconButton("Remove link", "close", () => r.remove())); r.get = () => ({label: a.value.trim(), url: b.value.trim()}); return r; };
  (c.links || []).forEach((l) => links.append(line(l)));
  return el("div", {class: "ui-stack narrow", "data-gap": "lg"}, group("Pictures", picture("avatar", "Channel picture", "Square, shown in a circle."), picture("banner", "Banner", "Wide, about 6 to 1.")),
    card("About the channel", el("form", {class: "ui-form", onsubmit: working(async () => { await save(c, {name: name.value.trim(), description: about.value.trim(), support: sup.value.trim(), links: [...links.children].map((r) => r.get()).filter((l) => l.url)}, "Saved and signed. Followers get it at their next check."); go(`#/channel/${c.id}`); })}, field("Name", name), field("About", about), el("fieldset", {class: "ui-field"}, el("legend", {class: "ui-label", text: "Links"}), links, el("div", {class: "ui-actions"}, button("Add a link", () => { links.append(line()); links.lastChild.querySelector("input").focus(); }, {size: "sm", ico: "plus"}))), field("Support", sup, "Shown on your channel's About page. RayTube takes no part in payments."), el("div", {class: "ui-actions"}, button("Save", null, {variant: "primary", attrs: {type: "submit"}})))),
    group("Being found", toggleRow("List in other nodes' search", "Nodes that ask yours for a list can show this channel. Without it, people find you through links.", !!c.index, (v) => save(c, {index: v}))),
    group("Channel ID", row("Signed with your key", c.id, button("Copy", () => copy(c.id), {size: "sm"}))));
}

async function playlists(c) {
  const vs = (await act("videos", {channel: c.id})).filter((v) => v.status === "ready"), by = new Map(vs.map((v) => [v.id, v]));
  const open = (p) => {
    let ids = [...(p?.videos || [])].filter((x) => by.has(x));
    const title = text(p?.title, {maxlength: 120, required: true}), desc = area(p?.description, {maxlength: 2000, rows: 2}), hidden = check("Keep it in the Studio for now", !!p?.hidden), list = el("ol", {class: "ui-media-list"}), pick = select([], "", {"aria-label": "Add a video"});
    const draw = () => {
      list.replaceChildren(...ids.map((x, i) => el("li", {class: "ui-media-row vrow"}, el("span", {class: "ui-media-num", text: i + 1}), el("span", {class: "ui-media-main"}, thumbOf(by.get(x)), el("span", {class: "ui-media-text"}, el("span", {class: "ui-media-title", text: by.get(x).title}), by.get(x).visibility !== "public" ? el("span", {class: "ui-media-sub", text: "Not public, so viewers don't see it here"}) : null)),
        iconButton("Move up", "chevron-up", () => { [ids[i - 1], ids[i]] = [ids[i], ids[i - 1]]; draw(); }, {disabled: i === 0}), iconButton("Move down", "chevron-down", () => { [ids[i + 1], ids[i]] = [ids[i], ids[i + 1]]; draw(); }, {disabled: i === ids.length - 1}), iconButton("Remove", "close", () => { ids.splice(i, 1); draw(); }))));
      const rest = vs.filter((v) => !ids.includes(v.id));
      pick.replaceChildren(el("option", {value: "", text: rest.length ? "Add a video…" : "All videos are in it"}), ...rest.map((v) => el("option", {value: v.id, text: v.title})));
    };
    pick.addEventListener("change", () => { if (pick.value) { ids.push(pick.value); draw(); } });
    draw();
    const d = dialog(p ? "Edit playlist" : "New playlist", el("form", {id: "pl", class: "ui-form", onsubmit: async (e) => { e.preventDefault(); try { await act("playlist.save", {channel: c.id, ...(p ? {id: p.id} : {}), title: title.value.trim(), description: desc.value.trim(), videos: ids, hidden: hidden.input.checked}); await refresh(); d.close(); say("Saved."); go(`#/channel/${c.id}/playlists`); } catch (err) { fail(err); } }}, field("Title", title), field("Description (optional)", desc), list, pick, hidden), {wide: true, guard: true, actions: [p ? button("Delete", async () => { if (await confirm(`Delete “${p.title}”?`, "The videos stay.", "Delete")) { try { await act("playlist.delete", {channel: c.id, id: p.id}); await refresh(); d.close(); go(`#/channel/${c.id}/playlists`); } catch (e) { fail(e); } } }, {variant: "quiet"}) : null, button("Save", null, {variant: "primary", attrs: {type: "submit", form: "pl"}})]});
  };
  const ps = c.playlists || [];
  return el("div", {class: "ui-stack narrow"}, ps.length ? el("div", {class: "ui-settings"}, el("div", {class: "ui-settings-group"}, ps.map((p) => row(p.title, `${plural(p.videos.length, "video")}${p.hidden ? " · hidden" : ""}`, "", () => open(p))))) : el("p", {class: "ui-muted", text: "Playlists group videos on your channel page, in the order you choose. They are signed with the channel, so they show on mirrors and other nodes too."}), el("div", {class: "ui-actions"}, button("New playlist", () => open(null), {ico: "plus", variant: ps.length ? null : "primary"})));
}

async function mirrors(c) {
  const live = el("div", {}, el("p", {class: "ui-muted", text: "Checking who answers…"})), eps = area((c.endpoints || []).join("\n"), {rows: 3, placeholder: "https://mirror.example\nhttp://….onion", class: "ui-textarea mono", spellcheck: "false"});
  const look = async () => {
    try {
      const hs = await act("channel.availability", {channel: c.id});
      live.replaceChildren(hs.length ? el("ul", {class: "links"}, hs.map((h) => el("li", {}, status(h.ok ? (h.behind ? "warning" : "success") : "danger", h.ok ? (h.behind ? "Behind" : "Up to date") : "No answer"), el("span", {}, el("strong", {text: h.self ? "This node" : "Mirror"}), el("br"), el("code", {text: h.endpoint}), el("br"), el("span", {class: "ui-muted", text: h.ok ? `Has ${h.videos} of your ${h.checked} newest videos · answered in ${(h.ms / 1000).toFixed(1)} s` : h.error || ""}))))) : el("p", {class: "ui-muted", text: "No public address yet, so nobody outside can watch. "}, el("a", {href: "#/reach", text: "Set one up"}), "."));
    } catch (e) { live.replaceChildren(el("p", {text: e.message})); }
  };
  look();
  const offers = (c.offers || []).map((o) => el("li", {}, icon("server"), el("span", {}, el("code", {text: o.endpoint}), el("br"), el("span", {class: "ui-muted", text: "Offered " + ago(o.at)})), el("span", {class: "ui-actions"}, button("Accept", () => act("mirror.answer", {channel: c.id, endpoint: o.endpoint, accept: true}).then(async () => { await refresh(); say("Players switch to it when this node is off or busy."); go(`#/channel/${c.id}/mirrors`); }, fail), {size: "sm", variant: "primary"}), button("Decline", () => act("mirror.answer", {channel: c.id, endpoint: o.endpoint, accept: false}).then(async () => { await refresh(); go(`#/channel/${c.id}/mirrors`); }, fail), {size: "sm", variant: "quiet"}))));
  return el("div", {class: "ui-stack narrow", "data-gap": "lg"}, offers.length ? card("Someone offers to mirror you", el("p", {class: "ui-muted", text: "These nodes say they keep copies of your public videos. Accept one and it goes into your signed list, so players find it. A mirror can't change your videos, but it does see its own visitors, so accept the ones you trust with that."}), el("ul", {class: "links"}, offers)) : null,
    card("Who serves this channel now", live, el("div", {class: "ui-actions"}, button("Check again", look, {size: "sm", ico: "refresh"}))),
    card("Ask someone to mirror you", el("p", {text: "Send your follow link to a person with their own RayTube node. They follow it with “keep copies”, and their offer shows up here. Two mirrors in different homes keep your videos playing through almost anything."})),
    card("Addresses in your signed list", el("form", {class: "ui-form", onsubmit: working(async () => { await save(c, {endpoints: eps.value.split(/\s+/).filter(Boolean)}, "Saved and signed."); go(`#/channel/${c.id}/mirrors`); })}, field("Other addresses, one a line", eps, "This node's own address is always there."), el("div", {class: "ui-actions"}, button("Save", null, {attrs: {type: "submit"}})))));
}

async function rules(c) {
  const com = select(POLICY, c.comments || "registered"), words = area((c.blocked_words || []).join("\n"), {rows: 4}), people = area((c.moderators || []).join("\n"), {rows: 3, class: "ui-textarea mono", spellcheck: "false"});
  return el("div", {class: "ui-stack narrow", "data-gap": "lg"}, card("Comments and chat", el("form", {class: "ui-form", onsubmit: working(async () => save(c, {comments: com.value, blocked_words: words.value.split("\n").map((x) => x.trim()).filter(Boolean)}))}, field("Who can comment", com, "Each video can have its own rule."), field("Blocked words, one a line", words, "A comment with one waits for you. A chat message with one isn't posted. Comments with links always wait for you."), el("div", {class: "ui-actions"}, button("Save", null, {variant: "primary", attrs: {type: "submit"}})))),
    S.status.in_sol ? card("Moderators", el("p", {class: "ui-muted", text: "People you know in Sol can remove messages and mute people, from their own Sol. They can't publish or change the channel."}), el("form", {class: "ui-form", onsubmit: working(async () => { await act("channel.moderators", {channel: c.id, people: people.value.split(/\s+/).filter(Boolean)}); await refresh(); say("Saved."); })}, field("Sol IDs, one a line", people), el("div", {class: "ui-actions"}, button("Save", null, {attrs: {type: "submit"}})))) : null,
    c.chat_bans?.length ? card("Banned names", el("ul", {class: "links"}, c.chat_bans.map((h) => el("li", {}, el("span", {text: h}), button("Let back in", () => act("chat.ban", {channel: c.id, handle: h, unban: true}).then(async () => { await refresh(); go(`#/channel/${c.id}/rules`); }, fail), {size: "sm", variant: "quiet"}))))) : null);
}

async function move(c) {
  const h = text("", {placeholder: c.handle, autocapitalize: "none", required: true}), moved = check("It has moved, and goes on somewhere else", false, "Only stops serving it here. Without this, followers and mirrors are told the channel is closed for good.");
  return el("div", {class: "ui-stack narrow", "data-gap": "lg"}, card("Move to another computer", el("p", {text: `The file holds the channel's key, its videos (${bytes(c.used_bytes)}), captions, playlists and comments. On the other computer, open Studio, Channels, and bring it in. The channel keeps its ID, so followers stay.`}), note("warning", el("p", {text: "Whoever has this file can publish as you. Keep it like a key, and stop publishing from here once it's running there."})), el("div", {class: "ui-actions"}, linkButton("Download the channel", "/api/export/" + c.id, {ico: "download", download: ""}))),
    card("Close the channel", el("p", {text: "Removes its videos, comments, chats and key from this computer. This can't be undone. Download the channel first if you may want it back."}), el("form", {class: "ui-form", onsubmit: working(async () => { if (h.value.trim() !== c.handle) throw new Error(`Type ${c.handle} to confirm.`); if (!(await confirm(`Close ${c.name} for good?`, "Its videos and key are deleted from this computer.", "Close the channel"))) return; await act("channel.delete", {channel: c.id, handle: c.handle, moved: moved.input.checked}); await refresh(); say("Closed."); go("#/channels"); })}, field(`Type the handle, ${c.handle}, to confirm`, h), moved, el("div", {class: "ui-actions"}, button("Close the channel", null, {variant: "danger", attrs: {type: "submit"}})))));
}
