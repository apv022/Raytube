// The player alone, for other sites' pages. Options in the address: t (start), autoplay=1, muted=1,
// loop=1, end (stop there).
import {el, icon, mediaURL, watchPath} from "./lib.js";
import {getVideo, getNode, sources, getManifest} from "./data.js";
import {Player} from "./player.js";

const RT = (window.RT = {page: "embed"});
const [, , ch, vid] = location.pathname.split("/"), q = new URLSearchParams(location.search);
(async () => {
  try {
    const [d] = await Promise.all([getVideo(ch, vid), getNode()]), bases = sources(d);
    const begin = () => {
      const p = new Player({title: d.title, artist: d.profile.name, poster: bases.length && !d.sensitive ? mediaURL(bases[0], ch, vid, "thumb.jpg") : "", chapters: d.chapters, duration: d.duration, RT, embed: true, autostart: q.get("autoplay") === "1" || !!d.sensitive});
      RT.video = p.video;
      RT.player = p;
      if (q.get("muted") === "1") p.video.muted = true;
      p.video.loop = q.get("loop") === "1";
      const end = Number(q.get("end"));
      if (end > 0) p.video.addEventListener("timeupdate", () => { if (p.video.currentTime >= end) p.video.pause(); });
      p.root.append(el("a", {class: "e-title", href: watchPath(ch, vid), target: "_blank", rel: "noopener"}, el("strong", {text: d.title}), el("span", {text: d.profile.name + " on RayTube"})));
      document.body.replaceChildren(p.root);
      getManifest(d, bases).then((m) => p.setVideo({ch, vid, manifest: m, bases, start: Number(q.get("t") || q.get("start")) || 0}), (e) => p.say(e.message));
    };
    if (d.sensitive) document.body.replaceChildren(el("div", {class: "player gate"}, icon("eye-off"), el("p", {text: "The creator marked this as sensitive."}), el("button", {class: "ui-button", type: "button", text: "Show it", onclick: begin})));
    else begin();
  } catch { document.body.replaceChildren(el("div", {class: "player gate"}, icon("offline"), el("p", {text: "This video isn't available."}))); }
})();
