export type Settings = { theme: "dark" | "light"; accent: string; fontSize: number };

export const DEFAULT_SETTINGS: Settings = { theme: "dark", accent: "#c8102e", fontSize: 13 };

export function loadSettings(): Settings {
  try {
    const stored = JSON.parse(localStorage.getItem("crimson.settings") || "{}") as Partial<Settings>;
    return {
      theme: stored.theme === "light" ? "light" : "dark",
      accent: typeof stored.accent === "string" && /^#[\da-f]{6}$/i.test(stored.accent) ? stored.accent : DEFAULT_SETTINGS.accent,
      fontSize: typeof stored.fontSize === "number" && Number.isFinite(stored.fontSize)
        ? Math.min(16, Math.max(12, stored.fontSize))
        : DEFAULT_SETTINGS.fontSize,
    };
  }
  catch { return DEFAULT_SETTINGS; }
}
