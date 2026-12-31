// Chart colours. Categorical order and steps are the validated default of our
// data-viz palette (checked for colour-blind separation in both themes).

export const THEMES = {
  light: { bg: "#ffffff", text: "#1b1d21", muted: "#5b6270", grid: "#e8eaee", axis: "#b9bec8", nan: "#dfe1e6",
    series: ["#257de0", "#f47230", "#00b894", "#f2a600", "#ee7fac", "#008a17", "#6a4ce2", "#ec4647"] },
  dark: { bg: "#14171c", text: "#e6e8ec", muted: "#9aa2b1", grid: "#262b34", axis: "#495061", nan: "#2c313b",
    series: ["#338ced", "#e76624", "#00a888", "#d28e05", "#e24d8b", "#0aac23", "#9887ef", "#eb6263"] },
};
export const isDark = () => getComputedStyle(document.documentElement).colorScheme === "dark" ||
  (document.documentElement.dataset.uiTheme !== "light" && matchMedia("(prefers-color-scheme: dark)").matches);
export const theme = () => THEMES[isDark() ? "dark" : "light"];

/** Beyond eight series the hues repeat with a dash, never alone. */
export const seriesColor = (t, i) => t.series[i % 8];
export const seriesDash = i => [[], [7, 4], [2, 3], [9, 3, 2, 3], [12, 4], [4, 6]][Math.floor(i / 8) % 6];

const STOPS = {
  viridis: ["#440154", "#482475", "#414487", "#355f8d", "#2a788e", "#21918c", "#22a884", "#44bf70", "#7ad151", "#bddf26", "#fde725"],
  blue: ["#eaf3fe", "#cce3fd", "#9dc8f7", "#6aabf1", "#338ced", "#2370cd", "#1757ac", "#0e3d7e"],
  diverging: ["#0f4a96", "#2370cd", "#6aabf1", "#b6d5f8", "#e4e4e4", "#f8c0bb", "#ef8580", "#d3403f", "#8f1d22"],
  gray: ["#111111", "#f5f5f5"],
};
export const MAPS = { viridis: "Viridis", diverging: "Blue to red", blue: "Blue", gray: "Gray" };
const luts = {};
/** 256 RGB triples. */
export function lut(name) {
  if (luts[name]) return luts[name];
  const s = (STOPS[name] || STOPS.viridis).map(c => [1, 3, 5].map(i => parseInt(c.slice(i, i + 2), 16)));
  const out = new Uint8Array(768);
  for (let i = 0; i < 256; i++) {
    const p = i / 255 * (s.length - 1), k = Math.min(s.length - 2, Math.floor(p)), f = p - k;
    for (let c = 0; c < 3; c++) out[i * 3 + c] = Math.round(s[k][c] * (1 - f) + s[k + 1][c] * f);
  }
  return luts[name] = out;
}
export function range(values) {
  let lo = Infinity, hi = -Infinity;
  for (const v of values) if (v != null && isFinite(v)) { if (v < lo) lo = v; if (v > hi) hi = v; }
  return lo <= hi ? [lo, hi] : [0, 1];
}
/** A signed quantity gets a map with its middle at zero. */
export function autoMap([lo, hi]) {
  return lo < 0 && hi > 0 && Math.min(-lo, hi) > 0.05 * Math.max(-lo, hi) ? "diverging" : "viridis";
}
export const spanFor = (map, [lo, hi]) => {
  if (map === "diverging" && lo < 0 && hi > 0) { const m = Math.max(-lo, hi); return [-m, m]; }
  return !(hi - lo > 1e-9 * Math.max(Math.abs(lo), Math.abs(hi))) ? [lo - (Math.abs(lo) || 1) * 0.5, hi + (Math.abs(hi) || 1) * 0.5] : [lo, hi];
};
