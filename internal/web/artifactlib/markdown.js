// Lounge Markdown view: renders the document embedded as JSON in
// <script id="lounge-doc"> with marked, highlights code with highlight.js,
// and draws ```mermaid blocks when mermaid is loaded. Runs only on the
// preview address, inside the sandbox.
(function () {
  "use strict";
  var doc = JSON.parse(document.getElementById("lounge-doc").textContent);
  var out = document.getElementById("doc");
  out.innerHTML = marked.parse(doc.text, { gfm: true });
  // Links leave the preview in a new tab.
  out.querySelectorAll("a[href]").forEach(function (a) {
    if (!/^#/.test(a.getAttribute("href"))) { a.target = "_blank"; a.rel = "noopener noreferrer"; }
  });
  var diagrams = [];
  out.querySelectorAll("pre > code").forEach(function (code) {
    var lang = (code.className.match(/language-([\w-]+)/) || [])[1];
    if (lang === "mermaid") {
      var div = document.createElement("div");
      div.className = "mermaid";
      div.textContent = code.textContent;
      code.parentNode.replaceWith(div);
      diagrams.push(div);
      return;
    }
    if (window.hljs) {
      try {
        if (lang && hljs.getLanguage(lang)) code.innerHTML = hljs.highlight(code.textContent, { language: lang }).value;
        else code.innerHTML = hljs.highlightAuto(code.textContent).value;
        code.classList.add("hljs");
      } catch (e) { /* leave it plain */ }
    }
  });
  if (diagrams.length && window.mermaid) {
    var dark = window.matchMedia && matchMedia("(prefers-color-scheme: dark)").matches;
    mermaid.initialize({ startOnLoad: false, securityLevel: "strict", theme: dark ? "dark" : "default" });
    mermaid.run({ nodes: diagrams }).catch(function (e) {
      var p = document.createElement("p");
      p.className = "err";
      p.textContent = "A diagram couldn't be drawn: " + (e && e.message ? e.message : e);
      out.appendChild(p);
    });
  }
})();
