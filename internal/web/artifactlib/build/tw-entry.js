import { compile } from "tailwindcss";
import indexCSS from "tailwindcss/index.css";
import preflightCSS from "tailwindcss/preflight.css";
import themeCSS from "tailwindcss/theme.css";
import utilitiesCSS from "tailwindcss/utilities.css";
// Tailwind for previews: compiles the classes found on the page into a
// <style>, and again whenever new classes appear. Offline, no CDN.
const sheets = { "tailwindcss": indexCSS, "tailwindcss/index.css": indexCSS, "tailwindcss/preflight.css": preflightCSS,
  "tailwindcss/preflight": preflightCSS, "tailwindcss/theme.css": themeCSS, "tailwindcss/theme": themeCSS,
  "tailwindcss/utilities.css": utilitiesCSS, "tailwindcss/utilities": utilitiesCSS };
let compiler, seen = new Set(), style, pending = false;
async function setup() {
  compiler = await compile('@import "tailwindcss";', {
    base: "/",
    loadStylesheet: async (id) => ({ path: id, base: "/", content: sheets[id] ?? "" }),
    loadModule: async () => { throw new Error("plugins aren't available in previews"); },
  });
  style = document.createElement("style");
  style.id = "lounge-tailwind";
  document.head.appendChild(style);
  scan();
  new MutationObserver(() => { if (!pending) { pending = true; queueMicrotask(() => { pending = false; scan(); }); } })
    .observe(document.documentElement, { subtree: true, childList: true, attributes: true, attributeFilter: ["class"] });
}
function scan() {
  let grew = false;
  for (const el of document.querySelectorAll("[class]")) {
    const cls = typeof el.className === "string" ? el.className : el.getAttribute("class") || "";
    for (const c of cls.split(/\s+/)) if (c && !seen.has(c)) { seen.add(c); grew = true; }
  }
  if (grew || !style.textContent) style.textContent = compiler.build([...seen]);
}
window.LoungeTailwind = setup();
