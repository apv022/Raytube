// Theme and text size, through the kit's stored preferences. The accent is RayTube's own.
import {load, save} from "../ui/js/prefs.js";
export {load};
export function set(k, v) {
  const p = {...load(), [k]: v};
  save(p);
  const d = document.documentElement.dataset;
  p.theme === "auto" ? delete d.uiTheme : (d.uiTheme = p.theme);
  p.text === "default" ? delete d.uiText : (d.uiText = p.text);
}
