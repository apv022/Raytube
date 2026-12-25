// Comments, reports, blocks and the record of changes.
import {el, act, S, refresh, icon, button, iconButton, dialog, ago, plural, say, fail, go, head, card, empty, field, area, status, confirm, working, channelOf, linkButton, stamp, REASONS, row, group} from "./common.js";

export async function comments([tab = "waiting"]) {
  const [held, reports] = await Promise.all([act("comments", {held: true}), act("reports", {state: "open"})]);
  S.held = held.length; S.reports = reports.length;
  const tabs = [["waiting", "Waiting", held.length], ["all", "All comments"], ["reports", "Reports", reports.length], ["blocked", "Blocked"], ["log", "Changes"]];
  const body = await ({waiting: () => list(held, true), all: async () => list(await act("comments"), false), reports: () => reportList(reports), blocked, log}[tab] || (() => list(held, true)))();
  return {node: [head("Comments"), el("nav", {class: "ui-tablinks", "aria-label": "Comments"}, tabs.map(([k, t, n]) => el("a", {href: "#/comments/" + k, "aria-current": k === tab ? "page" : null}, t, n ? el("span", {class: "ui-badge", text: n}) : null))), body], on: ["comment", "report"], reload: true};
}
function list(cs, held) {
  if (!cs.length) return held ? empty("comment", "Nothing waiting", "Comments with links or blocked words wait here, and all of them if you choose so for a channel.") : empty("comment", "No comments yet");
  const ol = el("ol", {class: "comments narrow"});
  cs.forEach((c) => {
    const ch = channelOf(c.channel), li = el("li", {class: "comment ui-card"}), done = (t) => { li.remove(); say(t); };
    const run = (op, t) => () => act("comment.moderate", {video: c.video, seq: c.seq, do: op}).then(() => done(t), fail);
    const slot = el("div");
    li.append(el("p", {class: "c-head"}, el("strong", {text: c.handle}), c.role === "creator" ? el("span", {class: "ui-badge", text: "You"}) : null, el("span", {class: "ui-muted", text: ago(c.at)}), c.held ? status("warning", "Waiting: " + c.held) : null), el("p", {class: "pre", text: c.text}), el("p", {class: "ui-muted"}, "On ", el("a", {href: "#/video/" + c.video, text: c.title})),
      el("div", {class: "ui-actions"}, c.held ? button("Show it", run("approve", "Shown."), {size: "sm", variant: "primary"}) : null, button("Reply", () => { const t = area("", {rows: 2, maxlength: 2000, "aria-label": "Reply"}); slot.replaceChildren(el("form", {class: "ui-form", onsubmit: working(async () => { if (c.held) await act("comment.moderate", {video: c.video, seq: c.seq, do: "approve"}); await act("comment.reply", {video: c.video, parent: c.seq, text: t.value}); slot.replaceChildren(); say("Replied."); })}, t, el("div", {class: "ui-actions"}, button(c.held ? "Show it and reply" : "Reply", null, {size: "sm", variant: "primary", attrs: {type: "submit"}})))); t.focus(); }, {size: "sm"}),
        !c.held && !c.parent ? button(c.pinned ? "Unpin" : "Pin", () => act("comment.moderate", {video: c.video, seq: c.seq, do: c.pinned ? "unpin" : "pin"}).then(() => go("#/comments/all"), fail), {size: "sm"}) : null,
        button("Delete", run("delete", "Deleted."), {size: "sm"}), c.role === "creator" ? null : button("Ban", async () => { if (await confirm(`Ban ${c.handle}?`, "They can't comment or chat on this channel any more, and this comment goes.", "Ban")) { try { const v = (await act("videos")).find((x) => x.id === c.video); await act("chat.ban", {channel: v.channel, handle: c.handle}); await act("comment.moderate", {video: c.video, seq: c.seq, do: "delete"}); await refresh(); done("Banned."); } catch (e) { fail(e); } } }, {size: "sm", variant: "quiet"})), slot);
    ol.append(li);
  });
  return ol;
}
function reportList(rs) {
  if (!rs.length) return empty("flag", "No open reports", "Visitors can report a video, a channel, a comment or a chat message. Reports come only to you.");
  return el("ol", {class: "comments narrow"}, rs.map((r) => {
    const mine = !!channelOf(r.channel), li = el("li", {class: "comment ui-card"});
    const close = (state, t) => act("report.close", {id: r.id, state}).then(() => { li.remove(); say(t); }, fail);
    li.append(el("p", {class: "c-head"}, status("warning", REASONS[r.reason] || r.reason), el("span", {class: "ui-muted", text: `${{video: "Video", channel: "Channel", comment: "Comment", chat: "Chat message"}[r.kind]} · ${ago(r.at)}${r.by ? " · by " + r.by : ""}`})), r.title ? el("p", {}, el("strong", {text: r.title})) : null, r.text ? el("blockquote", {class: "pre", text: `${r.handle ? r.handle + ": " : ""}${r.text}`}) : null, r.note ? el("p", {class: "pre", text: "They wrote: " + r.note}) : null,
      el("div", {class: "ui-actions"}, r.kind === "video" ? linkButton("Look at it", mine ? "#/video/" + r.target : `/w/${r.channel}/${r.target}`, {"data-size": "sm"}) : r.kind === "channel" ? linkButton("Look at it", "/c/" + r.channel, {"data-size": "sm"}) : null,
        r.kind === "comment" ? button("Delete the comment", () => act("comment.moderate", {video: r.target, seq: r.seq, do: "delete"}).then(() => close("resolved", "Deleted."), fail), {size: "sm", variant: "primary"}) : r.kind === "chat" ? button("Remove the message", () => act("chat.delete", {stream: r.stream || r.target, seq: r.seq}).then(() => close("resolved", "Removed."), fail), {size: "sm", variant: "primary"}) : mine ? null : button("Block the channel here", async () => { if (await confirm("Block this channel on your node?", "It isn't listed, fetched, mirrored or served here any more. Its copies are deleted.", "Block")) act("block", {channel: r.channel}).then(() => close("resolved", "Blocked."), fail); }, {size: "sm", variant: "primary"}),
        button("Mark as dealt with", () => close("resolved", "Closed."), {size: "sm"}), button("Dismiss", () => close("dismissed", "Dismissed."), {size: "sm", variant: "quiet"})));
    return li;
  }));
}
async function blocked() {
  const bc = S.settings.blocked_channels || [], words = area((S.settings.blocked_words || []).join("\n"), {rows: 5});
  return el("div", {class: "ui-stack narrow", "data-gap": "lg"}, card("Blocked words on the whole node", el("form", {class: "ui-form", onsubmit: working(async () => { S.settings = await act("settings.update", {blocked_words: words.value.split("\n").map((x) => x.trim()).filter(Boolean)}); say("Saved."); })}, field("One a line", words, "For every channel here. Comments with one wait for you, chat messages with one aren't posted."), el("div", {class: "ui-actions"}, button("Save", null, {variant: "primary", attrs: {type: "submit"}})))),
    card("Blocked channels", bc.length ? el("ul", {class: "links"}, bc.map((c) => el("li", {}, el("code", {text: c}), button("Unblock", () => act("block", {channel: c, unblock: true}).then(async () => { await refresh(); go("#/comments/blocked"); }, fail), {size: "sm"})))) : el("p", {class: "ui-muted", text: "None. You can block a followed channel under Network, or from a report. A blocked channel is never listed, fetched or served here."})),
    card("Banned names", S.channels.some((c) => c.chat_bans?.length) ? el("ul", {class: "links"}, S.channels.flatMap((c) => (c.chat_bans || []).map((h) => el("li", {}, el("span", {text: `${h} on ${c.name}`}), button("Let back in", () => act("chat.ban", {channel: c.id, handle: h, unban: true}).then(async () => { await refresh(); go("#/comments/blocked"); }, fail), {size: "sm"}))))) : el("p", {class: "ui-muted", text: "None."})));
}
async function log() {
  const es = await act("audit");
  return el("div", {class: "ui-stack narrow"}, el("p", {class: "ui-muted", text: "Changes to what others see or who may do what, with the device or helper that made them. Kept only on this computer."}), es.length ? el("ol", {class: "ui-media-list"}, es.slice(0, 200).map((e) => el("li", {class: "ui-media-row"}, el("span", {class: "ui-media-text"}, el("span", {class: "ui-media-title", text: e.action.replace(/^raytube\./, "").replace(/[._]/g, " ")}), el("span", {class: "ui-media-sub", text: `${stamp(e.at)} · ${e.by}`}))))) : el("p", {text: "Nothing yet."}));
}
