import { useCallback, useEffect, useState } from "react";

/**
 * Theme preference store shared across the console UI.
 *
 * The preference ("dark" | "light" | "auto") is persisted under
 * `THEME_STORAGE_KEY`; the resolved theme is mirrored onto
 * `<html data-theme>` / `data-theme-pref` and the `<meta name="theme-color">`
 * tag so the browser chrome matches the app.
 *
 * `web/public/theme-init.js` performs the same resolution synchronously
 * before React mounts (zero-FOUC under the strict `script-src 'self'` CSP);
 * keep both implementations in sync.
 */

export type ThemePref = "dark" | "light" | "auto";
export type ResolvedTheme = "dark" | "light";

export const THEME_STORAGE_KEY = "yumme:theme";

const THEME_PREFS: readonly ThemePref[] = ["dark", "light", "auto"];

/** Browser-chrome colors mirrored into `<meta name="theme-color">`. */
const RESOLVED_THEME_COLORS: Record<ResolvedTheme, string> = {
  dark: "#0b0d10",
  light: "#f4f5f7",
};

/** In-tab event dispatched by `applyTheme` after the theme is applied. */
const THEME_CHANGE_EVENT = "yumme:theme-change";

function isThemePref(value: unknown): value is ThemePref {
  return typeof value === "string" && (THEME_PREFS as readonly string[]).includes(value);
}

function prefersLightScheme(): boolean {
  try {
    if (typeof window !== "undefined" && typeof window.matchMedia === "function") {
      return window.matchMedia("(prefers-color-scheme: light)").matches;
    }
  } catch {
    // matchMedia can be missing or fail in restricted environments; treat as dark.
  }
  return false;
}

export function getThemePref(): ThemePref {
  try {
    const stored = window.localStorage.getItem(THEME_STORAGE_KEY);
    return isThemePref(stored) ? stored : "dark";
  } catch {
    // Storage can be unavailable (disabled, private mode); fall back to dark.
    return "dark";
  }
}

export function resolveTheme(pref: ThemePref): ResolvedTheme {
  if (pref === "light") return "light";
  if (pref === "auto") return prefersLightScheme() ? "light" : "dark";
  return "dark";
}

function applyDocumentTheme(pref: ThemePref, resolved: ResolvedTheme): void {
  const root = document.documentElement;
  root.setAttribute("data-theme", resolved);
  root.setAttribute("data-theme-pref", pref);
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) {
    meta.setAttribute("content", RESOLVED_THEME_COLORS[resolved]);
  }
}

export function applyTheme(pref: ThemePref): ResolvedTheme {
  try {
    window.localStorage.setItem(THEME_STORAGE_KEY, pref);
  } catch {
    // Persistence is best-effort; the theme still applies for this session.
  }
  const resolved = resolveTheme(pref);
  applyDocumentTheme(pref, resolved);
  try {
    window.dispatchEvent(new Event(THEME_CHANGE_EVENT));
  } catch {
    // Event dispatch should never break theme application.
  }
  return resolved;
}

export function cycleThemePref(current: ThemePref): ThemePref {
  if (current === "dark") return "light";
  if (current === "light") return "auto";
  return "dark";
}

export function useTheme(): {
  pref: ThemePref;
  resolved: ResolvedTheme;
  setPref: (next: ThemePref) => void;
  cycle: () => void;
} {
  const [pref, setPref] = useState<ThemePref>(() => getThemePref());
  const [resolved, setResolved] = useState<ResolvedTheme>(() => resolveTheme(getThemePref()));

  // Keep React state and the document attributes in sync with every change
  // source: in-tab `yumme:theme-change` events, cross-tab `storage` events,
  // and OS scheme flips while in `auto` mode. Re-applying the document theme
  // is idempotent and covers cases where the DOM was not updated by the
  // change source (e.g. another tab changed the stored preference).
  useEffect(() => {
    const sync = () => {
      const nextPref = getThemePref();
      const nextResolved = resolveTheme(nextPref);
      applyDocumentTheme(nextPref, nextResolved);
      setPref(nextPref);
      setResolved(nextResolved);
    };

    window.addEventListener(THEME_CHANGE_EVENT, sync);
    window.addEventListener("storage", sync);

    const media =
      typeof window.matchMedia === "function"
        ? window.matchMedia("(prefers-color-scheme: light)")
        : null;
    if (media) {
      // Safari < 14 only exposes the deprecated addListener/removeListener API.
      if (typeof media.addEventListener === "function") {
        media.addEventListener("change", sync);
      } else if (typeof media.addListener === "function") {
        media.addListener(sync);
      }
    }

    return () => {
      window.removeEventListener(THEME_CHANGE_EVENT, sync);
      window.removeEventListener("storage", sync);
      if (media) {
        if (typeof media.removeEventListener === "function") {
          media.removeEventListener("change", sync);
        } else if (typeof media.removeListener === "function") {
          media.removeListener(sync);
        }
      }
    };
  }, []);

  const setPrefAndApply = useCallback((next: ThemePref) => {
    applyTheme(next);
    // applyTheme also dispatches the in-tab change event; update eagerly as
    // well so state stays correct even if dispatch is unavailable.
    setPref(next);
    setResolved(resolveTheme(next));
  }, []);

  const cycle = useCallback(() => {
    setPrefAndApply(cycleThemePref(getThemePref()));
  }, [setPrefAndApply]);

  return { pref, resolved, setPref: setPrefAndApply, cycle };
}
