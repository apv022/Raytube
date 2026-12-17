// RayTube: a hero of nodes streaming to viewers (with a node that drops out
// and players moving to a mirror), and the uplink planner built from the
// README's bandwidth table.

const reduce = matchMedia("(prefers-reduced-motion: reduce)").matches;
const SILVER = "#dde1e7", AMBER = "#f5a524", RED = "#e5484d";

function fit(cv: HTMLCanvasElement, ctx: CanvasRenderingContext2D) {
  const dpr = Math.min(2, devicePixelRatio || 1);
  const w = cv.clientWidth, h = cv.clientHeight;
  cv.width = Math.max(1, w * dpr); cv.height = Math.max(1, h * dpr);
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  return { w, h };
}

// a node drawn like the RayTube mark: a ring with three small rings
function node(ctx: CanvasRenderingContext2D, x: number, y: number, r: number, col: string, alpha: number, pulse = 0) {
  ctx.save();
  ctx.globalAlpha = alpha;
  ctx.strokeStyle = col; ctx.fillStyle = "#0b0d10";
  ctx.shadowColor = col; ctx.shadowBlur = 18 + pulse * 20;
  ctx.lineWidth = Math.max(1.5, r * 0.2);
  ctx.beginPath(); ctx.arc(x, y + r * 0.2, r * 0.78, 0, Math.PI * 2); ctx.fill(); ctx.stroke();
  const s = r * 0.32;
  for (const a of [-Math.PI / 2, Math.PI / 6, (5 * Math.PI) / 6]) {
    const px = x + Math.cos(a) * r * 1.12, py = y + r * 0.2 + Math.sin(a) * r * 1.12;
    ctx.beginPath(); ctx.arc(px, py, s, 0, Math.PI * 2); ctx.fill(); ctx.stroke();
  }
  ctx.restore();
}

/* ---------- hero: nodes and viewers ---------- */
function hero(cv: HTMLCanvasElement) {
  const ctx = cv.getContext("2d")!;
  let w = 0, h = 0, run = true;
  type N = { x: number; y: number; r: number; down: number };
  type V = { x: number; y: number; vx: number; vy: number; to: number; from: number; sw: number; ph: number };
  let nodes: N[] = [], views: V[] = [];
  let seed = 7;
  const rnd = () => { const x = Math.sin(++seed * 12.9898) * 43758.5453; return x - Math.floor(x); };
  const calm = (x: number) => {
    if (w < 900) return 0.38;
    const a = Math.min(1, Math.max(0, (x - w * 0.38) / (w * 0.2)));
    return 0.12 + 0.88 * a * a * (3 - 2 * a);
  };
  const layout = () => {
    ({ w, h } = fit(cv, ctx));
    seed = 7;
    const wide = w >= 900;
    const pts = wide ? [[0.66, 0.2], [0.92, 0.36], [0.56, 0.62], [0.84, 0.8], [0.22, 0.3]] : [[0.8, 0.12], [0.2, 0.55], [0.85, 0.75]];
    nodes = pts.map(([x, y], i) => ({ x: x * w, y: y * h, r: i === 0 ? 16 : 11, down: 0 }));
    views = [];
    const count = wide ? 70 : 34;
    for (let i = 0; i < count; i++) {
      const x = rnd() * w, y = h * 0.08 + rnd() * h * 0.86;
      let best = 0, bd = 1e9;
      nodes.forEach((n, j) => { const d = Math.hypot(n.x - x, n.y - y); if (d < bd) { bd = d; best = j; } });
      views.push({ x, y, vx: (rnd() - 0.5) * 0.08, vy: (rnd() - 0.5) * 0.08, to: best, from: best, sw: 1, ph: rnd() });
    }
  };
  layout(); addEventListener("resize", layout);
  new IntersectionObserver((es) => (run = es[0].isIntersecting)).observe(cv);
  let last = 0, nextDrop = 2600, dropT = 0;
  const pick = (v: V, skip: number) => {
    let best = -1, bd = 1e9;
    nodes.forEach((n, j) => { if (j === skip || n.down > 0) return; const d = Math.hypot(n.x - v.x, n.y - v.y); if (d < bd) { bd = d; best = j; } });
    return best;
  };
  const draw = (t: number) => {
    if (!reduce) requestAnimationFrame(draw);
    if (!run && !reduce) return;
    const dt = last ? Math.min(50, t - last) : 16; last = t;
    // every few seconds a node stops answering; its players move on
    dropT += dt;
    if (!reduce && dropT > nextDrop) {
      dropT = 0; nextDrop = 5200 + rnd() * 2500;
      const live = nodes.map((n, i) => (n.down > 0 ? -1 : i)).filter((i) => i >= 0);
      const k = live[Math.floor(rnd() * live.length)];
      nodes[k].down = 3400; // the README's measured failover time
      for (const v of views) if (v.to === k) { const j = pick(v, k); if (j >= 0) { v.from = k; v.to = j; v.sw = 0; } }
    }
    for (const n of nodes) if (n.down > 0) n.down = Math.max(0, n.down - dt);
    ctx.clearRect(0, 0, w, h);
    // streams
    for (const v of views) {
      if (!reduce) { v.x += v.vx * dt * 0.06; v.y += v.vy * dt * 0.06; if (v.x < 0 || v.x > w) v.vx *= -1; if (v.y < 0 || v.y > h) v.vy *= -1; }
      v.sw = Math.min(1, v.sw + dt / 900);
      const n = nodes[v.to], f = nodes[v.from];
      const nx = f.x + (n.x - f.x) * v.sw, ny = f.y + (n.y - f.y) * v.sw;
      const a = calm(v.x) * calm(nx);
      const mx = (nx + v.x) / 2 + (ny - v.y) * 0.18, my = (ny + v.y) / 2 - (nx - v.x) * 0.18;
      ctx.globalAlpha = 0.16 * a + (v.sw < 1 ? 0.25 * a : 0);
      ctx.strokeStyle = v.sw < 1 ? AMBER : SILVER; ctx.lineWidth = 1;
      ctx.beginPath(); ctx.moveTo(nx, ny); ctx.quadraticCurveTo(mx, my, v.x, v.y); ctx.stroke();
      // a packet travelling down the stream
      v.ph = (v.ph + dt / 1600) % 1;
      const p = v.ph, q = 1 - p;
      const px = q * q * nx + 2 * q * p * mx + p * p * v.x, py = q * q * ny + 2 * q * p * my + p * p * v.y;
      ctx.globalAlpha = 0.9 * a; ctx.fillStyle = v.sw < 1 ? AMBER : SILVER;
      ctx.beginPath(); ctx.arc(px, py, 1.6, 0, Math.PI * 2); ctx.fill();
      ctx.globalAlpha = 0.75 * calm(v.x);
      ctx.fillStyle = "#0b0d10"; ctx.strokeStyle = v.sw < 1 ? AMBER : "#9aa1ad"; ctx.lineWidth = 1.4;
      ctx.beginPath(); ctx.arc(v.x, v.y, 3, 0, Math.PI * 2); ctx.fill(); ctx.stroke();
    }
    ctx.globalAlpha = 1;
    nodes.forEach((n, i) => {
      const down = n.down > 0;
      const pulse = reduce ? 0 : (Math.sin(t / 600 + i) + 1) / 2;
      node(ctx, n.x, n.y, n.r, down ? RED : SILVER, (down ? 0.55 : 0.9) * calm(n.x), down ? 0 : pulse * 0.4);
      if (down && w >= 900) {
        ctx.globalAlpha = calm(n.x);
        ctx.font = "600 11px ui-monospace, monospace"; ctx.textAlign = "center"; ctx.fillStyle = RED;
        ctx.fillText("not answering", n.x, n.y + n.r * 2.4);
        ctx.globalAlpha = 1;
      }
    });
  };
  requestAnimationFrame(draw);
}

/* ---------- uplink planner ---------- */
// Mb/s per viewer, from the README's bandwidth table
const RATE: Record<string, number> = { "1080": 5.6, "720": 3.2, "480": 1.7, "360": 1.0 };
const ORDER = ["1080", "720", "480", "360"];

function planner(root: HTMLElement) {
  const cv = root.querySelector<HTMLCanvasElement>("[data-plan-cv]")!;
  const ctx = cv.getContext("2d")!;
  const kill = root.querySelector<HTMLButtonElement>("[data-kill]")!;
  const o = (k: string) => root.querySelector<HTMLElement>(`[data-o="${k}"]`)!;
  const st = { up: 20, res: "720", n: 12, m: 1, dead: false, moving: 0 };
  let w = 0, h = 0;
  type P = { x: number; y: number; tx: number; ty: number; node: number; q: string; c: string; ph: number };
  let people: P[] = [];
  type Nd = { x: number; y: number; load: number; cap: number; q: string; dead: boolean };
  let nds: Nd[] = [];

  const size = () => { ({ w, h } = fit(cv, ctx)); place(); };
  // the best rendition, at or below the one picked, that fits k people in cap
  const fitRes = (k: number, cap: number) => {
    for (const r of ORDER.slice(ORDER.indexOf(st.res))) if (k * RATE[r] <= cap + 1e-9) return r;
    return "";
  };
  const place = () => {
    const total = st.m + 1;
    nds = Array.from({ length: total }, (_, i) => ({
      x: w * ((i + 1) / (total + 1)), y: Math.max(64, h * 0.22), load: 0, cap: st.up, q: st.res, dead: i === 0 && st.dead,
    }));
    // split viewers between nodes roughly, the way "first to answer" would
    const alive = nds.map((n, i) => (n.dead ? -1 : i)).filter((i) => i >= 0);
    let s = 3;
    const rnd = () => { const x = Math.sin(++s * 78.233) * 43758.5453; return x - Math.floor(x); };
    while (people.length < st.n) people.push({ x: w / 2, y: h, tx: 0, ty: 0, node: 0, q: st.res, c: SILVER, ph: Math.random() });
    people.length = st.n;
    const cols = Math.min(st.n, w < 520 ? 10 : 15);
    const gw = Math.min(w - 40, cols * 30);
    people.forEach((p, i) => {
      const col = i % cols, row = Math.floor(i / cols);
      p.tx = w / 2 - gw / 2 + (col + 0.5) * (gw / cols);
      p.ty = h * 0.55 + row * 26;
      const weights = alive.map((j, k) => (k === 0 ? 1.4 : 1)); // the origin tends to answer first
      let r = rnd() * weights.reduce((a, b) => a + b, 0), pick = alive[0] ?? -1;
      for (let k = 0; k < alive.length; k++) { r -= weights[k]; if (r <= 0) { pick = alive[k]; break; } }
      p.node = pick;
    });
    for (const n of nds) n.load = 0;
    for (const p of people) if (p.node >= 0) nds[p.node].load++;
    for (const n of nds) n.q = n.dead ? "" : fitRes(n.load, n.cap);
    for (const p of people) {
      const n = p.node >= 0 ? nds[p.node] : null;
      if (!n || !n.q) { p.q = ""; p.c = RED; }
      else { p.q = n.q; p.c = n.q === st.res ? SILVER : AMBER; }
    }
  };

  const say = () => {
    const rate = RATE[st.res];
    const per = Math.floor(st.up / rate + 1e-9);
    o("up").textContent = `${st.up} Mb/s`;
    o("rate").textContent = `${rate} Mb/s each`;
    o("n").textContent = String(st.n);
    o("m").textContent = st.m ? String(st.m) : "none";
    o("cap").innerHTML = `${per}<small>${per === 1 ? "person" : "people"} per node</small>`;
    const at360 = Math.floor(st.up / RATE["360"] + 1e-9);
    o("say").textContent = `A ${st.up} Mb/s uplink serves about ${per} at ${st.res}p` +
      (st.res !== "360" ? ` or ${at360} at 360p.` : ".") +
      (st.m ? ` With ${st.m} ${st.m === 1 ? "mirror" : "mirrors"}, up to ${per * (st.m + 1)} in total, if viewers happen to spread evenly.` : "");
    const waiting = people.filter((p) => !p.q).length, stepped = people.filter((p) => p.q && p.q !== st.res).length;
    const nodeLine = nds.map((n, i) => {
      const name = i === 0 ? "Origin" : `Mirror ${i}`;
      if (n.dead) return `<b>${name}</b> <span class="live">stopped</span>`;
      const used = n.q ? (n.load * RATE[n.q]).toFixed(1) : st.up.toFixed(1);
      return `<b>${name}</b> ${n.load} at ${n.q ? n.q + "p" : "—"}, ${used}/${st.up} Mb/s`;
    }).join(" · ");
    let lead = waiting ? `<span class="live">${waiting} waiting.</span> ` : stepped ? `${stepped} stepped down. ` : `<span class="ok">Everyone at ${st.res}p.</span> `;
    if (st.moving > 0) lead = `Players moving to the mirror… `;
    else if (st.dead && !st.m) lead = `<span class="live">Origin stopped, and there's no mirror to move to.</span> `;
    o("hud").innerHTML = lead + nodeLine;
  };

  const update = () => { place(); say(); };

  root.addEventListener("input", (e) => {
    const t = e.target as HTMLInputElement;
    if (t.dataset.k === "up") st.up = +t.value;
    if (t.dataset.k === "n") st.n = +t.value;
    update();
  });
  root.addEventListener("click", (e) => {
    const b = (e.target as HTMLElement).closest<HTMLButtonElement>(".chips button");
    if (!b) return;
    const g = b.parentElement!;
    g.querySelectorAll("button").forEach((x) => x.setAttribute("aria-pressed", String(x === b)));
    if (g.dataset.k === "res") st.res = b.dataset.v!;
    if (g.dataset.k === "m") st.m = +b.dataset.v!;
    update();
  });
  kill.addEventListener("click", () => {
    const on = kill.getAttribute("aria-pressed") !== "true";
    kill.setAttribute("aria-pressed", String(on));
    kill.querySelector("span")!.textContent = on ? "Start the origin" : "Stop the origin";
    if (on) {
      // players keep their buffer, then move: 3.4 s in the README's test
      st.dead = true; st.moving = st.m ? 3400 : 0;
      nds[0].dead = true;
      for (const p of people) if (p.node === 0) { p.c = RED; p.q = ""; }
      if (!st.m) update(); else say();
    } else { st.dead = false; st.moving = 0; update(); }
  });

  size(); say();
  addEventListener("resize", size);
  let last = 0, run = true;
  new IntersectionObserver((es) => (run = es[0].isIntersecting)).observe(cv);
  const draw = (t: number) => {
    requestAnimationFrame(draw);
    if (!run) return;
    const dt = last ? Math.min(50, t - last) : 16; last = t;
    if (st.moving > 0) { st.moving -= dt; if (st.moving <= 0) { st.moving = 0; update(); } else if (Math.floor(st.moving / 500) !== Math.floor((st.moving + dt) / 500)) say(); }
    ctx.clearRect(0, 0, w, h);
    for (const p of people) {
      const k = reduce ? 1 : 1 - Math.pow(0.001, dt / 1000);
      p.x += (p.tx - p.x) * k; p.y += (p.ty - p.y) * k;
      const n = p.node >= 0 ? nds[p.node] : null;
      if (n && p.q) {
        const mx = (n.x + p.x) / 2, my = n.y + (p.y - n.y) * 0.25;
        ctx.globalAlpha = 0.22; ctx.strokeStyle = p.c; ctx.lineWidth = 1;
        ctx.beginPath(); ctx.moveTo(n.x, n.y + 10); ctx.quadraticCurveTo(mx, my, p.x, p.y); ctx.stroke();
        p.ph = (p.ph + dt / (p.q === "1080" ? 700 : p.q === "720" ? 900 : p.q === "480" ? 1200 : 1500)) % 1;
        const a = p.ph, b = 1 - a;
        const px = b * b * n.x + 2 * b * a * mx + a * a * p.x, py = b * b * (n.y + 10) + 2 * b * a * my + a * a * p.y;
        ctx.globalAlpha = 0.95; ctx.fillStyle = p.c; ctx.beginPath(); ctx.arc(px, py, 2, 0, Math.PI * 2); ctx.fill();
      }
      ctx.globalAlpha = 1;
      ctx.fillStyle = "#0b0d10"; ctx.strokeStyle = p.c; ctx.lineWidth = 2;
      ctx.shadowColor = p.c; ctx.shadowBlur = p.q ? 8 : 0;
      ctx.beginPath(); ctx.arc(p.x, p.y, 6, 0, Math.PI * 2); ctx.fill(); ctx.stroke();
      ctx.shadowBlur = 0;
      if (!p.q && !reduce) { // a small spinner for people waiting
        ctx.strokeStyle = RED; ctx.lineWidth = 1.5; ctx.beginPath();
        ctx.arc(p.x, p.y, 9.5, t / 200, t / 200 + 1.6); ctx.stroke();
      }
    }
    nds.forEach((n, i) => {
      const full = !n.dead && n.cap > 0 ? Math.min(1, (n.q ? n.load * RATE[n.q] : n.cap) / n.cap) : 0;
      node(ctx, n.x, n.y, i === 0 ? 15 : 12, n.dead ? RED : SILVER, n.dead ? 0.6 : 1);
      // uplink meter
      const bw = 64, bx = n.x - bw / 2, by = n.y + 34;
      ctx.fillStyle = "rgba(255,255,255,.08)"; ctx.beginPath(); ctx.roundRect(bx, by, bw, 5, 3); ctx.fill();
      ctx.fillStyle = full > 0.95 ? AMBER : SILVER; ctx.beginPath(); ctx.roundRect(bx, by, bw * full, 5, 3); ctx.fill();
      ctx.font = "600 11px ui-monospace, monospace"; ctx.textAlign = "center"; ctx.fillStyle = n.dead ? RED : "#9aa1ad";
      ctx.fillText(i === 0 ? "origin" : `mirror ${i}`, n.x, by + 20);
    });
  };
  requestAnimationFrame(draw);
}

const cv = document.querySelector<HTMLCanvasElement>("[data-hero]");
if (cv) hero(cv);
const pl = document.querySelector<HTMLElement>("[data-plan]");
if (pl) planner(pl);
