// Lounge Code: the live session page. Shows the session report, the
// workspace's changes and everything that was run, and keeps itself up to
// date by asking for what's new every few seconds. Runs on the preview
// address, in the sandbox; the initial state is embedded as JSON.
(function () {
  "use strict";
  var state = JSON.parse(document.getElementById("lounge-session").textContent);
  var app = document.getElementById("app");
  var base = location.pathname.replace(/session$/, ""); // …/_lounge/
  var events = state.events || [];
  var last = state.last || 0;
  var failures = 0;
  var mermaidLoading = null;

  function el(tag, attrs) {
    var e = document.createElement(tag);
    if (attrs) for (var k in attrs) {
      if (k === "text") e.textContent = attrs[k];
      else if (k === "class") e.className = attrs[k];
      else e.setAttribute(k, attrs[k]);
    }
    for (var i = 2; i < arguments.length; i++) {
      var c = arguments[i];
      if (c == null || c === false) continue;
      e.appendChild(typeof c === "string" ? document.createTextNode(c) : c);
    }
    return e;
  }
  function ago(t) {
    var s = Math.max(0, (Date.now() - new Date(t).getTime()) / 1000);
    if (s < 60) return "just now";
    if (s < 3600) return Math.floor(s / 60) + " min ago";
    if (s < 86400) return Math.floor(s / 3600) + " h ago";
    return new Date(t).toLocaleString();
  }
  function clock(t) { return new Date(t).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" }); }
  function secs(ms) { return ms < 1000 ? ms + " ms" : (ms / 1000).toFixed(ms < 10000 ? 1 : 0) + " s"; }
  var STATUS = { starting: "Starting", running: "Running", stopped: "Paused", failed: "Couldn't start" };

  // ------------------------------------------------------------ the parts

  var head = el("header", { class: "s-head" });
  var report = el("section", { class: "s-report" });
  var changes = el("section", { class: "s-changes" });
  var timeline = el("ol", { class: "s-timeline" });
  var live = el("span", { class: "s-live", role: "status" });
  app.append(head, report, changes,
    el("section", { class: "s-activity" }, el("h2", { text: "Activity" }), timeline));

  function renderHead() {
    var s = state.session;
    var parts = [];
    var src = s.source || {};
    var from = src.kind === "git" ? src.url + (src.branch ? " @ " + src.branch : "") : src.kind === "project" ? "files of " + (src.project || "a project") : src.kind === "local" ? "a folder" + (src.project ? " (" + src.project + ")" : "") : src.kind === "zip" ? "the .zip " + (src.project || "") : "an empty workspace";
    parts.push(
      el("div", { class: "s-title" },
        el("h1", { text: (s.report && s.report.title) || "Code session" }),
        el("span", { class: "s-pill s-" + s.status, text: STATUS[s.status] || s.status }), live),
      el("p", { class: "s-meta" },
        "Started from ", el("code", { text: from }), " in ", el("code", { text: s.image }),
        s.started_by ? " by " + s.started_by : "", " · " + ago(s.created_at) + " · last activity " + ago(s.last_used),
        s.network === "none" ? " · no network" : ""));
    if (s.error) parts.push(el("p", { class: "s-error", text: s.error }));
    head.replaceChildren.apply(head, parts);
    document.title = (s.report && s.report.title) || "Code session";
  }

  var reportKey = "";
  function renderReport() {
    var r = state.session.report || {};
    var key = (r.updated_at || "") + (r.markdown || "").length;
    if (key === reportKey) return;
    reportKey = key;
    if (!r.markdown) {
      report.replaceChildren(el("p", { class: "s-empty", text: "No report yet. A bot working here writes one as it goes; the activity below shows everything that happens." }));
      return;
    }
    var body = el("div");
    body.innerHTML = marked.parse(r.markdown, { gfm: true });
    body.querySelectorAll("a[href]").forEach(function (a) { a.target = "_blank"; a.rel = "noopener noreferrer"; });
    var diagrams = [];
    body.querySelectorAll("pre > code").forEach(function (code) {
      var lang = (code.className.match(/language-([\w-]+)/) || [])[1];
      if (lang === "mermaid") {
        var d = el("div", { class: "mermaid", text: code.textContent });
        code.parentNode.replaceWith(d);
        diagrams.push(d);
      } else if (window.hljs) {
        try { code.innerHTML = lang && hljs.getLanguage(lang) ? hljs.highlight(code.textContent, { language: lang }).value : hljs.highlightAuto(code.textContent).value; } catch (e) { /* plain */ }
      }
    });
    report.replaceChildren(body, el("p", { class: "s-by", text: "Report by " + (r.by || "someone") + ", updated " + ago(r.updated_at) }));
    if (diagrams.length) drawDiagrams(diagrams);
  }
  function drawDiagrams(nodes) {
    if (!mermaidLoading) mermaidLoading = new Promise(function (ok, bad) {
      var sc = el("script", { src: window.LOUNGE_LIB + "mermaid.min.js" });
      sc.onload = ok; sc.onerror = bad;
      document.head.appendChild(sc);
    }).then(function () {
      mermaid.initialize({ startOnLoad: false, securityLevel: "strict", theme: matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "default" });
    });
    mermaidLoading.then(function () { return mermaid.run({ nodes: nodes }); }).catch(function () { /* leave the text */ });
  }

  var diffShown = null;
  function renderChanges() {
    var d = state.diff || "";
    if (d === diffShown) return;
    diffShown = d;
    if (!d.trim()) { changes.replaceChildren(); changes.hidden = true; return; }
    changes.hidden = false;
    var parts = d.split(/^## diff\n/m);
    var status = (parts[0] || "").replace(/^## status\n/, "").trim();
    var diff = (parts[1] || "").replace(/^\n+/, "");
    var pre = el("pre", { class: "s-diff" });
    diff.split("\n").forEach(function (line) {
      var cls = /^\+(?!\+\+)/.test(line) ? "add" : /^-(?!--)/.test(line) ? "del" : /^@@/.test(line) ? "hunk" : /^(diff --git|index |\+\+\+|---)/.test(line) ? "file" : "";
      pre.appendChild(el("span", { class: cls, text: line + "\n" }));
    });
    var lines = status.split("\n");
    var files = lines.slice(1).filter(Boolean).length;
    changes.replaceChildren.apply(changes, [el("h2", { text: "Changes" }),
      el("p", { class: "s-meta" }, "Branch ", el("code", { text: (lines[0] || "").replace(/^## /, "").replace(/\.\.\..*$/, "") }), files ? " · " + files + " file" + (files === 1 ? "" : "s") + " changed or new" : " · nothing uncommitted"),
      files ? el("pre", { class: "s-gitstatus", text: lines.slice(1).join("\n") }) : null,
      diff.trim() ? el("details", { open: "" }, el("summary", { text: "Diff" }), pre) : null].filter(Boolean));
  }

  function eventItem(e) {
    var who = e.by ? (e.by_bot ? "🤖 " : "") + e.by : "";
    var li = el("li", { class: "s-ev s-k-" + e.kind, id: "e" + e.n });
    var meta = el("span", { class: "s-when", title: new Date(e.at).toLocaleString(), text: clock(e.at) });
    if (e.kind === "command") {
      var ok = e.exit === 0;
      var badge = e.timed_out ? el("span", { class: "s-badge s-bad", text: "⏱ time limit" })
        : el("span", { class: "s-badge " + (ok ? "s-ok" : "s-bad"), text: ok ? "✓" : "exit " + e.exit });
      var cmd = el("div", { class: "s-cmd" }, el("code", { text: "$ " + e.command }));
      var out = (e.output || "").replace(/\s+$/, "");
      li.append(el("div", { class: "s-line" }, meta, badge, el("span", { class: "s-who", text: who }), el("span", { class: "s-dur", text: secs(e.duration_ms || 0) })), cmd);
      if (out) {
        var det = el("details", {}, el("summary", { text: out.split("\n").length + " line" + (out.split("\n").length === 1 ? "" : "s") + " of output" + (e.truncated ? " (trimmed)" : "") }),
          el("pre", { class: "s-out", text: out }));
        if (!ok || out.split("\n").length <= 12) det.open = true;
        li.append(det);
      }
    } else if (e.kind === "write") {
      li.append(el("div", { class: "s-line" }, meta, el("span", { class: "s-badge s-edit", text: "✎" }), el("span", { class: "s-who", text: who }),
        el("span", {}, "wrote ", el("code", { text: e.path }), " (" + e.bytes + " bytes)")));
    } else if (e.kind === "report") {
      li.append(el("div", { class: "s-line" }, meta, el("span", { class: "s-badge s-edit", text: "📝" }), el("span", { class: "s-who", text: who }), el("span", { text: "updated the report: " + (e.text || "") })));
    } else {
      li.append(el("div", { class: "s-line" }, meta, el("span", { class: "s-badge", text: "•" }), el("span", { class: "s-who", text: who }), el("span", { text: e.text || "" })));
    }
    return li;
  }

  function addEvents(list) {
    var nearEnd = window.innerHeight + window.scrollY > document.body.scrollHeight - 160;
    list.forEach(function (e) {
      if (document.getElementById("e" + e.n)) return;
      timeline.appendChild(eventItem(e));
    });
    if (!timeline.children.length) timeline.appendChild(el("li", { class: "s-empty", text: "Nothing has happened yet." }));
    else timeline.querySelector(".s-empty")?.remove();
    if (nearEnd && list.length && events.length) window.scrollTo({ top: document.body.scrollHeight, behavior: "smooth" });
  }

  function render() { renderHead(); renderReport(); renderChanges(); }

  // ------------------------------------------------------------ live

  function poll() {
    fetch(base + "session.json?after=" + last, { cache: "no-store" }).then(function (r) {
      if (!r.ok) throw new Error(r.status === 404 ? "gone" : "HTTP " + r.status);
      return r.json();
    }).then(function (d) {
      failures = 0;
      if (d.next) { // a fresh link before this one runs out
        base = d.next + "_lounge/";
        try { history.replaceState(null, "", base + "session"); } catch (e) { /* sandboxed */ }
      }
      state.session = d.session;
      state.diff = d.diff;
      if (d.events && d.events.length) { events = events.concat(d.events); addEvents(d.events); }
      last = d.last || last;
      render();
      live.textContent = d.session.status === "stopped" ? "" : "● live";
      live.className = "s-live" + (d.session.status === "stopped" ? "" : " on");
      setTimeout(poll, document.hidden ? 15000 : 2500);
    }).catch(function (err) {
      failures++;
      if (String(err.message) === "gone") {
        live.textContent = "This session was deleted or this page was taken down.";
        live.className = "s-live off";
        return;
      }
      live.textContent = failures > 2 ? "Not updating (reload the page)" : "Reconnecting…";
      live.className = "s-live off";
      setTimeout(poll, Math.min(30000, 2500 * Math.pow(2, failures)));
    });
  }

  render();
  addEvents(events);
  live.textContent = state.session.status === "stopped" ? "" : "● live";
  live.className = "s-live on";
  setTimeout(poll, 2500);
})();
