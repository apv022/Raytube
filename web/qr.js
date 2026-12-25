// A small QR code maker for links (byte mode, error correction level M), drawn as an SVG path.
// Follows ISO/IEC 18004; written for RayTube, no third-party code.
const EXP = new Uint8Array(512), LOG = new Uint8Array(256);
for (let i = 0, x = 1; i < 255; i++) { EXP[i] = EXP[i + 255] = x; LOG[x] = i; x <<= 1; if (x & 256) x ^= 285; }
const mul = (a, b) => (a && b ? EXP[LOG[a] + LOG[b]] : 0);
// Level M, versions 1 to 20: error correction bytes per block, blocks in group 1, data bytes in each, blocks in group 2 (one byte more).
const M = [[10, 1, 16, 0], [16, 1, 28, 0], [26, 1, 44, 0], [18, 2, 32, 0], [24, 2, 43, 0], [16, 4, 27, 0], [18, 4, 31, 0], [22, 2, 38, 2], [22, 3, 36, 2], [26, 4, 43, 1],
  [30, 1, 50, 4], [22, 6, 36, 2], [22, 8, 37, 1], [24, 4, 40, 5], [24, 5, 41, 5], [28, 7, 45, 3], [28, 10, 46, 1], [26, 9, 43, 4], [26, 3, 44, 11], [26, 3, 41, 13]];
const ALIGN = [[], [6, 18], [6, 22], [6, 26], [6, 30], [6, 34], [6, 22, 38], [6, 24, 42], [6, 26, 46], [6, 28, 50], [6, 30, 54], [6, 32, 58], [6, 34, 62],
  [6, 26, 46, 66], [6, 26, 48, 70], [6, 26, 50, 74], [6, 30, 54, 78], [6, 30, 56, 82], [6, 30, 58, 86], [6, 34, 62, 90]];

function rs(data, n) {
  let g = [1];
  for (let i = 0; i < n; i++) { const h = new Array(g.length + 1).fill(0); g.forEach((c, j) => { h[j] ^= c; h[j + 1] ^= mul(c, EXP[i]); }); g = h; }
  const r = new Array(n).fill(0);
  for (const d of data) { const f = d ^ r.shift(); r.push(0); for (let j = 0; j < n; j++) r[j] ^= mul(g[j + 1], f); }
  return r;
}

export function matrix(text) {
  const bytes = new TextEncoder().encode(text);
  let v = 0;
  for (; v < 20; v++) { const [, a, d, b] = M[v]; if (bytes.length + (v < 9 ? 2 : 3) <= a * d + b * (d + 1)) break; }
  if (v === 20) return null;
  const [ec, n1, d1, n2] = M[v], total = n1 * d1 + n2 * (d1 + 1), bits = [];
  const put = (x, n) => { for (let i = n - 1; i >= 0; i--) bits.push((x >> i) & 1); };
  put(4, 4);
  put(bytes.length, v < 9 ? 8 : 16);
  for (const b of bytes) put(b, 8);
  put(0, Math.min(4, total * 8 - bits.length));
  while (bits.length % 8) bits.push(0);
  const data = [];
  for (let i = 0; i < bits.length; i += 8) data.push(parseInt(bits.slice(i, i + 8).join(""), 2));
  for (let p = 236; data.length < total; p ^= 236 ^ 17) data.push(p);
  const blocks = [], ecs = [];
  for (let i = 0, at = 0; i < n1 + n2; i++) { const l = d1 + (i >= n1 ? 1 : 0); blocks.push(data.slice(at, at + l)); ecs.push(rs(blocks[i], ec)); at += l; }
  const code = [];
  for (let i = 0; i <= d1; i++) for (const b of blocks) if (i < b.length) code.push(b[i]);
  for (let i = 0; i < ec; i++) for (const b of ecs) code.push(b[i]);

  const N = 17 + 4 * (v + 1), m = Array.from({length: N}, () => new Array(N).fill(null));
  const finder = (r, c) => { for (let i = -1; i < 8; i++) for (let j = -1; j < 8; j++) if (m[r + i]?.[c + j] !== undefined) m[r + i][c + j] = i >= 0 && i < 7 && j >= 0 && j < 7 && (i % 6 === 0 || j % 6 === 0 || (i > 1 && i < 5 && j > 1 && j < 5)) ? 1 : 0; };
  finder(0, 0); finder(0, N - 7); finder(N - 7, 0);
  for (const r of ALIGN[v]) for (const c of ALIGN[v]) if (m[r][c] === null) for (let i = -2; i < 3; i++) for (let j = -2; j < 3; j++) m[r + i][c + j] = Math.max(Math.abs(i), Math.abs(j)) !== 1 ? 1 : 0;
  for (let i = 8; i < N - 8; i++) { m[6][i] = i % 2 ? 0 : 1; m[i][6] = i % 2 ? 0 : 1; }
  m[N - 8][8] = 1;
  const fixed = m.map((r) => r.map((x) => x !== null));
  for (let i = 0; i < 9; i++) { fixed[8][i] = fixed[i][8] = true; if (i < 8) fixed[8][N - 1 - i] = fixed[N - 1 - i][8] = true; }
  if (v >= 6) {
    let r = v + 1;
    for (let i = 0; i < 12; i++) r = (r << 1) ^ ((r >> 11) * 0x1f25);
    const info = ((v + 1) << 12) | r;
    for (let i = 0; i < 18; i++) { const b = (info >> i) & 1, x = Math.floor(i / 3), y = (i % 3) + N - 11; m[x][y] = m[y][x] = b; fixed[x][y] = fixed[y][x] = true; }
  }
  let k = 0;
  for (let c = N - 1, up = true; c > 0; c -= 2, up = !up) {
    if (c === 6) c--;
    for (let i = 0; i < N; i++) for (const cc of [c, c - 1]) { const r = up ? N - 1 - i : i; if (!fixed[r][cc]) { m[r][cc] = k < code.length * 8 ? (code[k >> 3] >> (7 - (k & 7))) & 1 : 0; k++; } }
  }
  const masks = [(r, c) => (r + c) % 2, (r) => r % 2, (r, c) => c % 3, (r, c) => (r + c) % 3, (r, c) => ((r >> 1) + Math.floor(c / 3)) % 2, (r, c) => ((r * c) % 2) + ((r * c) % 3), (r, c) => (((r * c) % 2) + ((r * c) % 3)) % 2, (r, c) => (((r + c) % 2) + ((r * c) % 3)) % 2];
  let best = null, low = Infinity;
  masks.forEach((f, id) => {
    const q = m.map((r, i) => r.map((x, j) => (fixed[i][j] ? x : x ^ (f(i, j) === 0 ? 1 : 0))));
    let r = id; // level M is 00
    for (let i = 0; i < 10; i++) r = (r << 1) ^ ((r >> 9) * 0x537);
    const fmt = ((id << 10) | r) ^ 0x5412;
    for (let i = 0; i < 15; i++) {
      const b = (fmt >> i) & 1;
      if (i < 6) q[i][8] = b; else if (i < 8) q[i + 1][8] = b; else q[N - 15 + i][8] = b;
      if (i < 8) q[8][N - 1 - i] = b; else if (i < 9) q[8][15 - i] = b; else q[8][14 - i] = b;
    }
    q[N - 8][8] = 1;
    const s = penalty(q, N);
    if (s < low) { low = s; best = q; }
  });
  return best;
}
function penalty(q, N) {
  let s = 0, dark = 0;
  for (const g of [(i, j) => q[i][j], (i, j) => q[j][i]]) for (let i = 0; i < N; i++) {
    let run = 1, line = "";
    for (let j = 0; j < N; j++) { line += g(i, j); if (j && g(i, j) === g(i, j - 1)) { if (++run === 5) s += 3; else if (run > 5) s++; } else run = 1; }
    for (const p of ["10111010000", "00001011101"]) for (let at = line.indexOf(p); at >= 0; at = line.indexOf(p, at + 1)) s += 40;
  }
  for (let i = 0; i < N; i++) for (let j = 0; j < N; j++) { dark += q[i][j]; if (i && j && q[i][j] === q[i - 1][j] && q[i][j] === q[i][j - 1] && q[i][j] === q[i - 1][j - 1]) s += 3; }
  return s + Math.floor(Math.abs((dark * 100) / (N * N) - 50) / 5) * 10;
}

export function qr(text) {
  const m = matrix(text);
  if (!m) return null;
  const N = m.length + 8, ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg"), bg = document.createElementNS(ns, "rect"), p = document.createElementNS(ns, "path");
  svg.setAttribute("viewBox", `0 0 ${N} ${N}`);
  svg.setAttribute("role", "img");
  svg.setAttribute("aria-label", "QR code of the link");
  svg.setAttribute("class", "qr");
  bg.setAttribute("width", N); bg.setAttribute("height", N); bg.setAttribute("fill", "#fff");
  p.setAttribute("d", m.flatMap((r, i) => r.map((x, j) => (x ? `M${j + 4} ${i + 4}h1v1h-1z` : ""))).join(""));
  p.setAttribute("fill", "#000");
  svg.append(bg, p);
  return svg;
}
