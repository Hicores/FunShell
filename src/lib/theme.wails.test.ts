import { afterEach, expect, it, vi } from "vitest";
import { applyTheme } from "./theme";

const invokeGo = vi.hoisted(() => vi.fn().mockResolvedValue(undefined));
vi.mock("./wails", () => ({ isWails: () => true, invokeGo }));

afterEach(() => {
  invokeGo.mockClear();
  document.documentElement.removeAttribute("data-theme");
});

it("sends resolved system and manual themes to the Go window host", async () => {
  let dark = true;
  let changed: (() => void) | undefined;
  vi.stubGlobal("matchMedia", () => ({
    get matches() { return dark; },
    addEventListener: (_name: string, callback: () => void) => { changed = callback; },
    removeEventListener: () => { changed = undefined; },
  }));
  const dispose = applyTheme("system");
  expect(invokeGo).toHaveBeenLastCalledWith("set_window_theme", { theme: "dark" });
  dark = false;
  changed?.();
  expect(invokeGo).toHaveBeenLastCalledWith("set_window_theme", { theme: "light" });
  applyTheme("dark");
  expect(invokeGo).toHaveBeenLastCalledWith("set_window_theme", { theme: "dark" });
  expect(document.documentElement.dataset.theme).toBe("dark");
  dispose();
  vi.unstubAllGlobals();
});
