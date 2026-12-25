// Uploads that survive a dropped connection, a reload and a restart of the node: the file goes in
// pieces, and the node says where to carry on.
import {el, button, bytes, fail, say, req, S, act, confirm} from "./common.js";

const jobs = []; // {name, size, sent, state, file, id, replace, xhr}
const box = () => document.getElementById("uploads");
let running = false, onDone = () => {};
export const setDone = (f) => { onDone = f; };
export const active = () => jobs.some((j) => j.state === "sending" || j.state === "waiting");

export function add(file, meta, {replace} = {}) { jobs.push({name: meta?.title || file.name, size: file.size, sent: 0, state: "waiting", file, meta, replace}); draw(); pump(); }

export async function leftovers() {
  const ps = await req("/api/uploads").catch(() => []);
  for (const p of ps) if (!jobs.some((j) => j.id === p.id)) jobs.push({id: p.id, name: p.meta?.title || p.name, fileName: p.name, size: p.size, modified: p.modified, sent: p.offset, state: "paused", replace: p.replace});
  draw();
}

function draw() {
  box().replaceChildren(...jobs.map((j) => {
    const p = el("progress", {class: "ui-progress", max: j.size, value: j.sent, "aria-label": "Uploading " + j.name});
    const pick = el("input", {type: "file", hidden: true, onchange: () => {
      const f = pick.files[0];
      if (!f) return;
      if (f.size !== j.size || (j.modified && f.lastModified !== j.modified)) return say(`That isn't the same file. Choose ${j.fileName}, ${bytes(j.size)}.`, {tone: "danger"});
      j.file = f; j.state = "waiting"; draw(); pump();
    }});
    return el("div", {class: "ui-card up"}, el("div", {class: "up-text"}, el("strong", {text: j.name}), el("span", {class: "ui-muted", text: {waiting: "Waiting", sending: `${bytes(j.sent)} of ${bytes(j.size)}`, retry: `Connection dropped at ${bytes(j.sent)}. Trying again…`, paused: `Stopped at ${bytes(j.sent)} of ${bytes(j.size)}. Choose the same file to carry on.`, failed: j.error}[j.state]})), p,
      el("div", {class: "ui-actions"}, j.state === "paused" ? [pick, button("Choose the file", () => pick.click(), {size: "sm"})] : null, j.state === "failed" && j.file ? button("Try again", () => { j.state = "waiting"; draw(); pump(); }, {size: "sm"}) : null,
        button("Cancel", async () => { if (j.sent > 5e7 && !(await confirm("Cancel this upload?", `${bytes(j.sent)} of ${j.name} is already on the node and would be dropped.`, "Cancel upload"))) return; j.state = "gone"; j.xhr?.abort(); jobs.splice(jobs.indexOf(j), 1); draw(); if (j.id) req("/api/uploads/" + j.id, {method: "DELETE"}).catch(() => {}); }, {size: "sm", variant: "quiet"})));
  }));
}
const put = (j, blob) => new Promise((done, bad) => {
  const x = (j.xhr = new XMLHttpRequest()), from = j.sent;
  x.open("PUT", `/api/uploads/${j.id}?offset=${from}`);
  x.timeout = 300000;
  let shown = 0;
  x.upload.onprogress = (e) => { if (Date.now() - shown > 400) { shown = Date.now(); j.sent = from + e.loaded; draw(); } };
  x.onload = () => { let b = {}; try { b = JSON.parse(x.responseText); } catch { /* not JSON */ } j.sent = from; x.status < 300 || x.status === 409 ? done(b) : bad(Object.assign(new Error(b.error?.message || b.message || "The node refused it."), {final: x.status < 500 && x.status !== 408 && x.status !== 429})); };
  x.onerror = x.ontimeout = () => { j.sent = from; bad(new Error("dropped")); };
  x.onabort = () => { j.sent = from; bad(Object.assign(new Error("stopped"), {final: true})); };
  x.send(blob);
});
async function pump() {
  if (running) return;
  running = true;
  for (let j; (j = jobs.find((x) => x.state === "waiting")); ) {
    try {
      j.state = "sending";
      draw();
      let chunk = 8 << 20;
      if (!j.id) { const r = await req("/api/uploads", {method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify({name: j.file.name, size: j.file.size, modified: j.file.lastModified, replace: j.replace || "", meta: j.meta || {}})}); j.id = r.upload.id; chunk = r.chunk || chunk; }
      let tries = 0, video = null;
      while (!video && j.state !== "gone") {
        try {
          const r = await put(j, j.file.slice(j.sent, j.sent + chunk));
          j.sent = r.offset ?? j.sent; video = r.video; tries = 0; j.state = "sending"; draw();
        } catch (e) {
          if (e.final || j.state === "gone") throw e;
          j.state = "retry"; draw();
          await new Promise((r) => setTimeout(r, Math.min(30000, 1000 * 2 ** tries++)));
          const p = await req("/api/uploads/" + j.id).catch((x) => { if (x.status === 404) throw Object.assign(x, {final: true}); return null; });
          if (p) j.sent = p.offset;
        }
      }
      if (video) { jobs.splice(jobs.indexOf(j), 1); say(j.replace ? "New version sent. The old one plays until it's ready." : `“${j.name}” is on the node. It publishes when it's ready.`); onDone(video); }
    } catch (e) { if (j.state !== "gone") { j.state = "failed"; j.error = e.message; } }
    draw();
  }
  running = false;
}
addEventListener("beforeunload", (e) => { if (jobs.some((j) => ["sending", "waiting", "retry"].includes(j.state))) e.preventDefault(); });
