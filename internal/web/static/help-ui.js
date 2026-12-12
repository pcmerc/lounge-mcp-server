// Lounge — the help viewer (the text is in help.js).

import {
  fail, h, rpc, state
} from "./app.js";
import {
  renderMarkdown
} from "./chat.js";
import {
  dialog
} from "./dialogs.js";
import {
  featureOn
} from "./media.js";


// helpBody renders a topic: "## " and "### " lines are headings,
// {{shot:name|caption}} lines are screenshots (Help's are public files like
// Help itself; Admin help's come from an admin-only address), and the rest
// is the chat's Markdown.
function helpBody(text, admin) {
  const out = [];
  let chunk = [];
  const flush = () => { if (chunk.length) out.push(renderMarkdown(chunk.join("\n"))); chunk = []; };
  for (const line of text.split("\n")) {
    const head = /^(#{2,3})\s+(.*)$/.exec(line);
    const shot = /^\{\{shot:([a-z0-9-]+)\|([^}]+)\}\}\s*$/.exec(line);
    if (head) { flush(); out.push(h(head[1].length === 2 ? "h4" : "h5", { class: "help-h" }, head[2].replace(/\*\*/g, ""))); }
    else if (shot) {
      flush();
      const src = (admin ? "/ui/adminhelp/img/" : "/static/help/") + shot[1] + ".webp";
      out.push(h("figure", { class: "help-shot" },
        h("img", { src, alt: shot[2], loading: "lazy", decoding: "async" }),
        h("figcaption", {}, shot[2])));
    } else chunk.push(line);
  }
  flush();
  return out;
}

// showHelp: how to use the Lounge, leaving out features this server doesn't
// have. Topics are grouped in the menu; "?feature " lines are kept only when
// that feature is on; [[topic|words]] links to another topic; a search
// narrows the menu and marks the words on the page.
export async function showHelp(sectionId, { admin = false } = {}) {
  admin = admin && !!state.me?.is_admin;
  const { HELP } = await import("./help.js");
  // The admin guide comes from the server, which gives it only to admins.
  const ADMIN_HELP = admin ? (await rpc("adminHelp", {})).sections : [];
  const on = {
    images: () => state.images.enabled && state.images.generators.length > 0 && featureOn("pictures"),
    videos: () => state.videos.enabled && state.videos.generators.length > 0 && featureOn("videos"),
    files: () => state.files.enabled,
    web: () => state.web.ready && featureOn("web_search"),
    voice: () => (state.voices.enabled && state.voices.servers.length > 0 && featureOn("voice")) || (state.speech.servers.length > 0 && featureOn("dictation")),
    make_bots: () => state.me?.is_admin || featureOn("user_bots"),
    code: () => featureOn("code"),
    console: () => !!state.consoleInfo?.enabled,
    uploads: () => state.images.enabled && featureOn("uploads"),
    previews: () => featureOn("link_previews"),
    semantic: () => !!state.semantic,
    translation: () => !!state.translation?.on,
    feeds: () => featureOn("feeds"),
    memory: () => !!state.memory?.on,
    shares: () => (state.shares || []).length > 0,
    doclab_on: () => !!state.doclab,
    marks: () => !!state.documents?.marks,
  };
  const isOn = (f) => (on[f] ? !!on[f]() : true);
  const sections = (admin ? ADMIN_HELP : HELP.filter((s) => !s.when || isOn(s.when))).map((s) => ({
    ...s,
    body: s.body.split("\n").filter((l) => { const m = /^\?([a-z_]+) /.exec(l); return !m || isOn(m[1]); })
      .map((l) => l.replace(/^\?[a-z_]+ /, "")).join("\n"),
  }));
  const ids = new Set(sections.map((s) => s.id));
  const q = h("input", { type: "search", class: "sect-find", placeholder: "Search help", "aria-label": "Search help" });
  const nav = h("nav", { class: "help-nav", "aria-label": "Help topics" });
  const page = h("article", { class: "help-page msg-body sect-pane", tabindex: "-1" });
  let current = sections.find((s) => s.id === sectionId) || sections[0];

  // [[id|words]]: a button to that topic (plain words if it's hidden here).
  const links = (root) => {
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    const hits = [];
    while (walker.nextNode()) if (walker.currentNode.nodeValue.includes("[[")) hits.push(walker.currentNode);
    for (const node of hits) {
      const frag = document.createDocumentFragment();
      let last = 0;
      const text = node.nodeValue;
      for (const m of text.matchAll(/\[\[([a-z0-9-]+)\|([^\]]+)\]\]/g)) {
        frag.append(text.slice(last, m.index));
        const target = sections.find((s) => s.id === m[1]);
        frag.append(target && ids.has(m[1]) ? h("button", { type: "button", class: "help-xref", onclick: () => { q.value = ""; list(); show(target); } }, m[2]) : m[2]);
        last = m.index + m[0].length;
      }
      frag.append(text.slice(last));
      node.replaceWith(frag);
    }
  };
  // mark highlights the search words on the page.
  const mark = (root, term) => {
    if (!term) return null;
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    const nodes = [];
    while (walker.nextNode()) if (walker.currentNode.nodeValue.toLowerCase().includes(term)) nodes.push(walker.currentNode);
    let first = null;
    for (const node of nodes) {
      const text = node.nodeValue, low = text.toLowerCase();
      const frag = document.createDocumentFragment();
      let i = 0, j;
      while ((j = low.indexOf(term, i)) >= 0) {
        frag.append(text.slice(i, j));
        const el = h("mark", {}, text.slice(j, j + term.length));
        first = first || el;
        frag.append(el);
        i = j + term.length;
      }
      frag.append(text.slice(i));
      node.replaceWith(frag);
    }
    return first;
  };
  const show = (s) => {
    current = s;
    for (const b of nav.querySelectorAll("button")) { b.setAttribute("aria-current", String(b.dataset.id === s.id)); b.setAttribute("aria-selected", String(b.dataset.id === s.id)); }
    const wrap = h("div", {}, h("h3", {}, s.title), ...helpBody(s.body, admin));
    links(wrap);
    page.replaceChildren(...wrap.childNodes);
    page.scrollTop = 0;
    const first = mark(page, q.value.trim().toLowerCase());
    if (first) first.scrollIntoView({ block: "center" });
  };
  const list = () => {
    const term = q.value.trim().toLowerCase();
    const hits = sections.filter((s) => !term || (s.title + " " + s.body).toLowerCase().includes(term));
    const items = [];
    let group = null;
    for (const s of hits) {
      if (s.group && s.group !== group && !term) { group = s.group; items.push(h("p", { class: "help-group" }, group)); }
      items.push(h("button", { type: "button", class: "help-link sect-tab", dataset: { id: s.id }, onclick: () => show(s) }, h("span", {}, s.title)));
    }
    nav.replaceChildren(...(hits.length ? items : [h("p", { class: "subtle" }, "Nothing matches.")]));
    if (hits.length && !hits.includes(current)) show(hits[0]); else if (hits.length) show(current);
  };
  q.addEventListener("input", list);
  // Admins can switch between the two guides.
  const other = state.me?.is_admin ? h("button", { type: "button", class: "btn btn-quiet help-switch",
    onclick: () => showHelp(null, { admin: !admin }).catch(fail) }, admin ? "← Help for everyone" : "Admin help →") : null;
  dialog({ title: admin ? "Admin help" : "Help", sheet: true, body: h("div", { class: "help sectioned" }, h("div", { class: "help-side sect-nav" }, q, nav, other), page) });
  list();
}
