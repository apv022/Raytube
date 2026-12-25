// SHA-256 in plain JavaScript. The browser's own is only offered on HTTPS, localhost and .onion
// pages; a node watched over a plain local address needs this one.
const K = new Uint32Array(64);
for (let n = 2, i = 0; i < 64; n++) { let p = true; for (let d = 2; d * d <= n; d++) if (n % d === 0) { p = false; break; } if (p) K[i++] = (Math.cbrt(n) % 1) * 4294967296; }
const START = [0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19];
const w = new Int32Array(64);
function block(s, m, o) {
  for (let i = 0; i < 16; i++, o += 4) w[i] = (m[o] << 24) | (m[o + 1] << 16) | (m[o + 2] << 8) | m[o + 3];
  for (let i = 16; i < 64; i++) {
    const a = w[i - 15], b = w[i - 2];
    w[i] = (w[i - 16] + w[i - 7] + (((a >>> 7) | (a << 25)) ^ ((a >>> 18) | (a << 14)) ^ (a >>> 3)) + (((b >>> 17) | (b << 15)) ^ ((b >>> 19) | (b << 13)) ^ (b >>> 10))) | 0;
  }
  let a = s[0], b = s[1], c = s[2], d = s[3], e = s[4], f = s[5], g = s[6], h = s[7];
  for (let i = 0; i < 64; i++) {
    const t1 = (h + (((e >>> 6) | (e << 26)) ^ ((e >>> 11) | (e << 21)) ^ ((e >>> 25) | (e << 7))) + ((e & f) ^ (~e & g)) + K[i] + w[i]) | 0;
    const t2 = ((((a >>> 2) | (a << 30)) ^ ((a >>> 13) | (a << 19)) ^ ((a >>> 22) | (a << 10))) + ((a & b) ^ (a & c) ^ (b & c))) | 0;
    h = g; g = f; f = e; e = (d + t1) | 0; d = c; c = b; b = a; a = (t1 + t2) | 0;
  }
  s[0] += a; s[1] += b; s[2] += c; s[3] += d; s[4] += e; s[5] += f; s[6] += g; s[7] += h;
}
export function digest(bytes) { // Uint8Array → Uint32Array(8)
  const s = Uint32Array.from(START), n = bytes.length, full = n & ~63;
  for (let o = 0; o < full; o += 64) block(s, bytes, o);
  const rest = n - full, tail = new Uint8Array(rest < 56 ? 64 : 128), v = new DataView(tail.buffer);
  tail.set(bytes.subarray(full));
  tail[rest] = 0x80;
  v.setUint32(tail.length - 8, Math.floor(n / 536870912));
  v.setUint32(tail.length - 4, (n << 3) >>> 0);
  for (let o = 0; o < tail.length; o += 64) block(s, tail, o);
  return s;
}
export async function sha256(data) { // string, ArrayBuffer or Uint8Array → hex
  const b = typeof data === "string" ? new TextEncoder().encode(data) : new Uint8Array(data);
  if (globalThis.crypto?.subtle) return [...new Uint8Array(await crypto.subtle.digest("SHA-256", b))].map((x) => x.toString(16).padStart(2, "0")).join("");
  return [...digest(b)].map((x) => x.toString(16).padStart(8, "0")).join("");
}

// pow finds s so that SHA-256(challenge + ":" + s) starts with so many zero bits, in slices so the
// page stays responsive. It is what a new name or a report costs here, instead of a CAPTCHA.
export async function pow(challenge, bits) {
  const enc = new TextEncoder();
  for (let n = 0; ; ) {
    for (const end = n + 20000; n < end; n++) {
      const h = digest(enc.encode(challenge + ":" + n.toString(36)));
      if (bits <= 32 ? h[0] >>> (32 - bits) === 0 : h[0] === 0 && h[1] >>> (64 - bits) === 0) return n.toString(36);
    }
    await new Promise((r) => setTimeout(r));
  }
}
