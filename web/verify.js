// Checking signed catalogs in the browser, for channels this page fetches from another node
// itself. The rules match internal/catalog: canonical JSON, an Ed25519 signature under the key the
// channel ID names, and a digest for everything the catalog points to.

const B32 = "abcdefghijklmnopqrstuvwxyz234567";
export function channelKey(id) {
  if (!/^rt1[a-z2-7]{52}$/.test(id)) return null;
  const out = new Uint8Array(32);
  let bits = 0, acc = 0, n = 0;
  for (const c of id.slice(3)) {
    acc = (acc << 5) | B32.indexOf(c);
    bits += 5;
    if (bits >= 8) { bits -= 8; if (n < 32) out[n++] = (acc >> bits) & 255; acc &= (1 << bits) - 1; }
  }
  return out;
}

const str = (s) => JSON.stringify(s).replace(/\u2028/g, "\\u2028").replace(/\u2029/g, "\\u2029");

// canonical re-writes JSON text with sorted keys and no spaces, keeping numbers exactly as written
// and refusing repeated keys. Keys in drop are left out of the outermost object.
export function canonical(text, drop = []) {
  let i = 0, depth = 0;
  const bad = () => { throw new Error("bad JSON at " + i); };
  const ws = () => { while (" \t\n\r".includes(text[i]) && i < text.length) i++; };
  const string = () => {
    const from = i;
    if (text[i] !== '"') bad();
    for (i++; text[i] !== '"'; i++) { if (i >= text.length) bad(); if (text[i] === "\\") i++; }
    i++;
    return JSON.parse(text.slice(from, i));
  };
  const value = () => {
    if (++depth > 64) bad();
    ws();
    let out;
    const c = text[i];
    if (c === "{") {
      const m = new Map(), top = depth === 1;
      i++;
      ws();
      while (text[i] !== "}") {
        ws();
        const k = string();
        ws();
        if (text[i++] !== ":" || m.has(k)) bad();
        m.set(k, value());
        ws();
        if (text[i] === ",") { i++; ws(); if (text[i] === "}") bad(); } else if (text[i] !== "}") bad();
      }
      i++;
      if (top) for (const k of m.keys()) if (k !== k.toLowerCase()) bad();
      if (top) for (const k of drop) m.delete(k);
      out = "{" + [...m.keys()].sort().map((k) => str(k) + ":" + m.get(k)).join(",") + "}";
    } else if (c === "[") {
      const a = [];
      i++;
      ws();
      while (text[i] !== "]") {
        a.push(value());
        ws();
        if (text[i] === ",") { i++; ws(); if (text[i] === "]") bad(); } else if (text[i] !== "]") bad();
      }
      i++;
      out = "[" + a.join(",") + "]";
    } else if (c === '"') out = str(string());
    else {
      const m = /^(?:-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?|true|false|null)/.exec(text.slice(i, i + 64));
      if (!m) bad();
      i += m[0].length;
      out = m[0];
    }
    depth--;
    return out;
  };
  const out = value();
  ws();
  if (i !== text.length) bad();
  return out;
}

// checkCatalog returns the catalog if it is channel id's, with checked true when this browser
// could verify the signature. A signature that is wrong is always an error.
export async function checkCatalog(text, id) {
  const c = JSON.parse(text);
  if (c.type !== "raytube.catalog" || c.channel !== id) throw new Error("That address serves something else.");
  const signed = canonical(text, ["sig"]);
  let key;
  try { key = await crypto.subtle.importKey("raw", channelKey(id), {name: "Ed25519"}, false, ["verify"]); } catch { return {catalog: c, checked: false}; }
  const sig = Uint8Array.from(atob(c.sig || ""), (x) => x.charCodeAt(0));
  if (!(await crypto.subtle.verify({name: "Ed25519"}, key, sig, new TextEncoder().encode("raytube-catalog-v1\n" + signed)))) throw new Error("The channel's signature doesn't match. Someone may have changed this catalog.");
  return {catalog: c, checked: true};
}

// remoteCatalog fetches a channel straight from another node.
const cache = new Map();
export async function remoteCatalog(base, id, fresh) {
  const k = base + " " + id, hit = cache.get(k);
  if (hit && !fresh && Date.now() - hit.at < 60000) return hit.p;
  const p = (async () => {
    const r = await fetch(`${base}/c/${id}/catalog.json`, {credentials: "omit", redirect: "error", signal: AbortSignal.timeout(20000)});
    if (!r.ok) throw new Error("That node doesn't have the channel.");
    const text = await r.text();
    if (text.length > 4 << 20) throw new Error("That catalog is too large.");
    return checkCatalog(text, id);
  })();
  cache.set(k, {at: Date.now(), p});
  p.catch(() => cache.delete(k));
  return p;
}
