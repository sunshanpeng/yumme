import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  THEME_STORAGE_KEY,
  applyTheme,
  cycleThemePref,
  getThemePref,
  resolveTheme,
  useTheme,
} from "./theme";

type MediaQueryListener = (event: MediaQueryListEvent) => void;

interface MatchMediaStub {
  setMatches(matches: boolean): void;
  addEventListener: ReturnType<typeof vi.fn>;
  removeEventListener: ReturnType<typeof vi.fn>;
}

/**
 * Replace `window.matchMedia` with a controllable stub so tests can drive
 * `prefers-color-scheme: light` changes like an OS theme flip would.
 */
function stubMatchMedia(initialMatchesLight: boolean): MatchMediaStub {
  const listeners = new Set<MediaQueryListener>();
  let matches = initialMatchesLight;
  const mediaQueryList = {
    get matches() {
      return matches;
    },
    addEventListener: vi.fn((_type: string, listener: MediaQueryListener) => {
      listeners.add(listener);
    }),
    removeEventListener: vi.fn((_type: string, listener: MediaQueryListener) => {
      listeners.delete(listener);
    }),
    addListener: vi.fn(),
    removeListener: vi.fn(),
  };
  vi.stubGlobal(
    "matchMedia",
    vi.fn().mockImplementation(() => mediaQueryList),
  );
  return {
    addEventListener: mediaQueryList.addEventListener,
    removeEventListener: mediaQueryList.removeEventListener,
    setMatches(next: boolean) {
      matches = next;
      listeners.forEach((listener) =>
        listener({ matches: next } as MediaQueryListEvent),
      );
    },
  };
}

function ensureThemeColorMeta(): HTMLMetaElement {
  let meta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
  if (!meta) {
    meta = document.createElement("meta");
    meta.setAttribute("name", "theme-color");
    document.head.appendChild(meta);
  }
  return meta;
}

beforeEach(() => {
  window.localStorage.clear();
  document.documentElement.removeAttribute("data-theme");
  document.documentElement.removeAttribute("data-theme-pref");
  ensureThemeColorMeta().setAttribute("content", "#0b0d10");
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("THEME_STORAGE_KEY", () => {
  it("uses the shared yumme:theme storage key", () => {
    expect(THEME_STORAGE_KEY).toBe("yumme:theme");
  });
});

describe("getThemePref", () => {
  it("defaults to dark when nothing is stored", () => {
    expect(getThemePref()).toBe("dark");
  });

  it("returns the stored preference", () => {
    window.localStorage.setItem(THEME_STORAGE_KEY, "light");
    expect(getThemePref()).toBe("light");
  });

  it("falls back to dark for invalid stored values", () => {
    window.localStorage.setItem(THEME_STORAGE_KEY, "banana");
    expect(getThemePref()).toBe("dark");
  });
});

describe("resolveTheme", () => {
  it("resolves explicit dark regardless of the OS scheme", () => {
    stubMatchMedia(true);
    expect(resolveTheme("dark")).toBe("dark");
  });

  it("resolves explicit light regardless of the OS scheme", () => {
    stubMatchMedia(false);
    expect(resolveTheme("light")).toBe("light");
  });

  it("resolves auto to light when the OS prefers light", () => {
    stubMatchMedia(true);
    expect(resolveTheme("auto")).toBe("light");
  });

  it("resolves auto to dark when the OS prefers dark", () => {
    stubMatchMedia(false);
    expect(resolveTheme("auto")).toBe("dark");
  });

  it("resolves auto to dark when matchMedia is unavailable", () => {
    vi.stubGlobal("matchMedia", undefined);
    expect(resolveTheme("auto")).toBe("dark");
  });
});

describe("cycleThemePref", () => {
  it("cycles dark -> light -> auto -> dark", () => {
    expect(cycleThemePref("dark")).toBe("light");
    expect(cycleThemePref("light")).toBe("auto");
    expect(cycleThemePref("auto")).toBe("dark");
  });
});

describe("applyTheme", () => {
  it("persists the preference to localStorage", () => {
    applyTheme("light");
    expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBe("light");
  });

  it("sets data-theme and data-theme-pref on <html>", () => {
    applyTheme("light");
    expect(document.documentElement.getAttribute("data-theme")).toBe("light");
    expect(document.documentElement.getAttribute("data-theme-pref")).toBe("light");
  });

  it("updates the meta theme-color for dark and light", () => {
    const meta = ensureThemeColorMeta();
    applyTheme("light");
    expect(meta.getAttribute("content")).toBe("#f4f5f7");
    applyTheme("dark");
    expect(meta.getAttribute("content")).toBe("#0b0d10");
  });

  it("resolves auto against the OS scheme when applying", () => {
    stubMatchMedia(true);
    const resolved = applyTheme("auto");
    expect(resolved).toBe("light");
    expect(document.documentElement.getAttribute("data-theme")).toBe("light");
    expect(document.documentElement.getAttribute("data-theme-pref")).toBe("auto");
    expect(ensureThemeColorMeta().getAttribute("content")).toBe("#f4f5f7");
  });

  it("returns the resolved theme", () => {
    stubMatchMedia(false);
    expect(applyTheme("auto")).toBe("dark");
    expect(applyTheme("light")).toBe("light");
  });

  it("dispatches a yumme:theme-change event", () => {
    const listener = vi.fn();
    window.addEventListener("yumme:theme-change", listener);
    try {
      applyTheme("light");
      expect(listener).toHaveBeenCalledTimes(1);
    } finally {
      window.removeEventListener("yumme:theme-change", listener);
    }
  });
});

describe("useTheme", () => {
  it("starts dark by default", () => {
    const { result } = renderHook(() => useTheme());
    expect(result.current.pref).toBe("dark");
    expect(result.current.resolved).toBe("dark");
  });

  it("initializes from the stored preference", () => {
    window.localStorage.setItem(THEME_STORAGE_KEY, "light");
    const { result } = renderHook(() => useTheme());
    expect(result.current.pref).toBe("light");
    expect(result.current.resolved).toBe("light");
  });

  it("setPref applies, persists, and updates state", () => {
    const { result } = renderHook(() => useTheme());
    act(() => {
      result.current.setPref("light");
    });
    expect(result.current.pref).toBe("light");
    expect(result.current.resolved).toBe("light");
    expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBe("light");
    expect(document.documentElement.getAttribute("data-theme")).toBe("light");
    expect(document.documentElement.getAttribute("data-theme-pref")).toBe("light");
    expect(ensureThemeColorMeta().getAttribute("content")).toBe("#f4f5f7");
  });

  it("cycle walks dark -> light -> auto -> dark on <html>", () => {
    const { result } = renderHook(() => useTheme());
    act(() => {
      result.current.cycle();
    });
    expect(result.current.pref).toBe("light");
    expect(document.documentElement.getAttribute("data-theme-pref")).toBe("light");
    act(() => {
      result.current.cycle();
    });
    expect(result.current.pref).toBe("auto");
    expect(document.documentElement.getAttribute("data-theme-pref")).toBe("auto");
    act(() => {
      result.current.cycle();
    });
    expect(result.current.pref).toBe("dark");
    expect(document.documentElement.getAttribute("data-theme-pref")).toBe("dark");
  });

  it("re-resolves auto when the OS scheme changes", () => {
    const media = stubMatchMedia(false);
    const { result } = renderHook(() => useTheme());
    act(() => {
      result.current.setPref("auto");
    });
    expect(result.current.resolved).toBe("dark");
    act(() => {
      media.setMatches(true);
    });
    expect(result.current.resolved).toBe("light");
    expect(document.documentElement.getAttribute("data-theme")).toBe("light");
  });

  it("syncs when another caller applies a theme in the same tab", () => {
    const { result } = renderHook(() => useTheme());
    act(() => {
      applyTheme("light");
    });
    expect(result.current.pref).toBe("light");
    expect(result.current.resolved).toBe("light");
  });

  it("syncs from cross-tab storage events", () => {
    const { result } = renderHook(() => useTheme());
    act(() => {
      window.localStorage.setItem(THEME_STORAGE_KEY, "light");
      window.dispatchEvent(new Event("storage"));
    });
    expect(result.current.pref).toBe("light");
    expect(result.current.resolved).toBe("light");
  });

  it("cleans up its listeners on unmount", () => {
    const media = stubMatchMedia(false);
    const { unmount } = renderHook(() => useTheme());
    expect(media.addEventListener).toHaveBeenCalled();
    unmount();
    expect(media.removeEventListener).toHaveBeenCalled();
  });
});
