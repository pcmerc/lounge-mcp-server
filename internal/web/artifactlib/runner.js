// Lounge artifact runner: compiles a project's React (.jsx/.tsx) and
// TypeScript files in the browser with TypeScript's compiler, runs them as
// CommonJS modules, and shows the entry file's component. Runs only on the
// preview address, inside the sandbox. The page embeds the project's code
// files as JSON in <script id="lounge-files">.
(function () {
  "use strict";
  var data = JSON.parse(document.getElementById("lounge-files").textContent);
  var files = data.files || {};
  var libs = window.LoungeLibs || {};
  var cache = {};

  // Errors: a readable panel instead of a blank page.
  var shown = false;
  function showError(title, err) {
    if (shown) return;
    shown = true;
    var msg = err && (err.stack || err.message) ? String(err.message || err) : String(err);
    var box = document.createElement("div");
    box.setAttribute("role", "alert");
    box.style.cssText = "position:fixed;inset:auto 12px 12px 12px;max-height:60vh;overflow:auto;z-index:2147483647;" +
      "background:#fff4f2;color:#5b1a12;border:1px solid #e3a59a;border-radius:10px;padding:12px 14px;" +
      "font:13px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace;white-space:pre-wrap;box-shadow:0 6px 24px rgba(0,0,0,.15)";
    var h = document.createElement("strong");
    h.textContent = title;
    h.style.cssText = "display:block;font-family:system-ui,sans-serif;margin-bottom:6px";
    box.appendChild(h);
    box.appendChild(document.createTextNode(msg));
    (document.body || document.documentElement).appendChild(box);
  }
  window.addEventListener("error", function (e) { showError("This preview hit an error", e.error || e.message); });
  window.addEventListener("unhandledrejection", function (e) { showError("This preview hit an error", e.reason); });

  function dirname(p) { var i = p.lastIndexOf("/"); return i < 0 ? "" : p.slice(0, i); }
  function normalize(p) {
    var out = [];
    p.split("/").forEach(function (s) {
      if (s === "" || s === ".") return;
      if (s === "..") out.pop(); else out.push(s);
    });
    return out.join("/");
  }
  var exts = ["", ".tsx", ".ts", ".jsx", ".js", ".mjs", ".json", ".css", "/index.tsx", "/index.ts", "/index.jsx", "/index.js"];
  function findFile(base) {
    for (var i = 0; i < exts.length; i++) {
      if (Object.prototype.hasOwnProperty.call(files, base + exts[i])) return base + exts[i];
    }
    return null;
  }

  function compile(path, src) {
    var res = ts.transpileModule(src, {
      fileName: path,
      reportDiagnostics: true,
      compilerOptions: {
        jsx: ts.JsxEmit.ReactJSX, module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020,
        esModuleInterop: true, allowJs: true, isolatedModules: true,
      },
    });
    var errs = (res.diagnostics || []).filter(function (d) { return d.category === ts.DiagnosticCategory.Error; });
    if (errs.length) {
      var lines = errs.slice(0, 5).map(function (d) {
        var where = "";
        if (d.file && d.start != null) {
          var lc = d.file.getLineAndCharacterOfPosition(d.start);
          where = ":" + (lc.line + 1) + ":" + (lc.character + 1);
        }
        return path + where + "  " + ts.flattenDiagnosticMessageText(d.messageText, "\n");
      });
      throw new Error(lines.join("\n"));
    }
    return res.outputText;
  }

  function load(path) {
    if (cache[path]) return cache[path].exports;
    var module = { exports: {} };
    cache[path] = module;
    var src = files[path];
    if (/\.css$/i.test(path)) {
      var style = document.createElement("style");
      style.setAttribute("data-file", path);
      style.textContent = src;
      document.head.appendChild(style);
      return module.exports;
    }
    if (/\.json$/i.test(path)) {
      module.exports = JSON.parse(src);
      return module.exports;
    }
    var code = compile(path, src);
    var dir = dirname(path);
    var fn = new Function("require", "module", "exports", "process", code + "\n//# sourceURL=" + encodeURI(path));
    fn(function (spec) { return requireFrom(dir, spec); }, module, module.exports, { env: { NODE_ENV: "production" } });
    return module.exports;
  }

  function requireFrom(dir, spec) {
    if (Object.prototype.hasOwnProperty.call(libs, spec)) return libs[spec];
    if (/^(\.{1,2}\/|\/)/.test(spec)) {
      var base = normalize(spec.charAt(0) === "/" ? spec : (dir ? dir + "/" : "") + spec);
      var found = findFile(base);
      if (!found) throw new Error('Can\'t find "' + spec + '" (imported from ' + (dir || "the top folder") + "/). Is the file in the project?");
      return load(found);
    }
    var have = "react, react-dom, d3";
    throw new Error('The package "' + spec + '" isn\'t available in previews (they work offline). Available: ' + have +
      ". Write it with those, plain components, or inline SVG instead.");
  }

  function start() {
    var mod;
    try {
      mod = load(data.entry);
    } catch (err) {
      showError("This preview couldn't start", err);
      return;
    }
    var React = libs.react, client = libs["react-dom/client"];
    var Comp = mod && (mod.default || mod.App);
    if (!Comp && mod) {
      var fns = Object.keys(mod).filter(function (k) { return typeof mod[k] === "function" && /^[A-Z]/.test(k); });
      if (fns.length === 1) Comp = mod[fns[0]];
    }
    var root = document.getElementById("root");
    if (typeof Comp === "function" || (Comp && typeof Comp === "object" && Comp.$$typeof)) {
      if (!root.hasChildNodes()) client.createRoot(root).render(React.createElement(Comp));
    } else if (!root.hasChildNodes() && !document.body.querySelector(":scope > :not(#root):not(script):not(style)")) {
      showError("Nothing to show", data.entry + " doesn't export a component. Add `export default function App() { … }`.");
    }
  }
  start();
})();
