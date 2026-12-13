/**
 * Zero-FOUC theme hydration, loaded synchronously from <head> as an external
 * static file so it stays compliant with the strict `script-src 'self'` CSP
 * (no inline JS). It resolves the persisted theme preference before React
 * mounts; `web/src/lib/theme.ts` mirrors this exact resolution logic.
 */
(function () {
  try {
    var STORAGE_KEY = "yumme:theme";
    var stored = null;
    try {
      stored = window.localStorage.getItem(STORAGE_KEY);
    } catch (_) {
      stored = null;
    }
    var pref = stored === "light" || stored === "auto" ? stored : "dark";
    var resolved = "dark";
    if (pref === "auto") {
      try {
        resolved = window.matchMedia("(prefers-color-scheme: light)").matches
          ? "light"
          : "dark";
      } catch (_) {
        resolved = "dark";
      }
    } else if (pref === "light") {
      resolved = "light";
    }
    document.documentElement.setAttribute("data-theme", resolved);
    document.documentElement.setAttribute("data-theme-pref", pref);
    var meta = document.querySelector('meta[name="theme-color"]');
    if (meta) {
      meta.setAttribute("content", resolved === "light" ? "#f4f5f7" : "#0b0d10");
    }
  } catch (_) {
    // Never block rendering because of theme hydration failures.
  }
})();
