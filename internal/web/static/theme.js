// Lounge colour theme: light, dark or the system's, and a colour palette.
// Loaded before the stylesheet applies so the page never flashes the wrong
// colours; app.js changes it through window.loungeTheme.
(function () {
  var mode = "system", palette = "linen";
  try {
    mode = localStorage.getItem("lounge.theme") || "system";
    palette = localStorage.getItem("lounge.palette") || "linen";
  } catch (e) { /* private mode: the defaults */ }
  var mq = window.matchMedia ? window.matchMedia("(prefers-color-scheme: dark)") : null;
  function apply() {
    var dark = mode === "dark" || (mode !== "light" && !!(mq && mq.matches));
    var el = document.documentElement;
    el.setAttribute("data-scheme", dark ? "dark" : "light");
    el.setAttribute("data-palette", palette);
    el.setAttribute("data-theme", mode);
  }
  apply();
  if (mq && mq.addEventListener) mq.addEventListener("change", apply);
  window.loungeTheme = {
    get: function () { return { mode: mode, palette: palette }; },
    set: function (m, p) {
      mode = m === "light" || m === "dark" ? m : "system";
      palette = p || "linen";
      try { localStorage.setItem("lounge.theme", mode); localStorage.setItem("lounge.palette", palette); } catch (e) { /* not kept */ }
      apply();
    },
  };
})();
