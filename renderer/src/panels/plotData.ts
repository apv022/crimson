import type { EChartsOption } from "echarts";

const SERIES_COLORS = ["#ff5262", "#42d3bb", "#e6bc55", "#7b9cff", "#bd85ff", "#f28f50"];

type PlotRun = Pick<CrimsonRun, "tool_id" | "signals"> | null | undefined;

export type PlotData = {
  option: EChartsOption;
  signalCount: number;
  seriesCount: number;
  sampleCount: number;
};

type NormalizedSignal = {
  label: string;
  unit: string;
  points: Array<[number | null, number | null]>;
  sampleCount: number;
};

function getSignalParts(signal: unknown): NormalizedSignal | null {
  if (!signal || typeof signal !== "object") return null;

  const candidate = signal as { label?: unknown; unit?: unknown; time?: unknown; values?: unknown };
  if (!Array.isArray(candidate.time) || !Array.isArray(candidate.values)) return null;

  const length = Math.min(candidate.time.length, candidate.values.length);
  const points: NormalizedSignal["points"] = [];
  let sampleCount = 0;
  for (let index = 0; index < length; index += 1) {
    const time = candidate.time[index];
    const value = candidate.values[index];
    const validTime = typeof time === "number" && Number.isFinite(time);
    const validValue = typeof value === "number" && Number.isFinite(value);
    if (validTime && validValue) sampleCount += 1;
    // Nulls preserve gaps instead of joining points across malformed samples.
    points.push([validTime ? time : null, validValue ? value : null]);
  }

  if (sampleCount === 0) return null;
  const label = typeof candidate.label === "string" && candidate.label.trim()
    ? candidate.label.trim()
    : "Signal";
  const unit = typeof candidate.unit === "string" ? candidate.unit.trim() : "";
  return { label, unit, points, sampleCount };
}

function getIndependentVariableLabel(toolId: string | undefined): string {
  if (toolId === "experiment-lab") return "Launch speed (m/s)";
  if (toolId === "physics2d" || toolId === "mechanics") return "Time (s)";
  return "Independent variable";
}

/** Convert possibly untrusted run data into finite, unit-aware ECharts series. */
export function buildPlotData(run: PlotRun): PlotData {
  const inputSignals: unknown[] = Array.isArray(run?.signals) ? run.signals : [];
  const signals = inputSignals.map(getSignalParts).filter((signal): signal is NormalizedSignal => signal !== null);
  const units = [...new Set(signals.map(signal => signal.unit))];
  const unitIndex = new Map(units.map((unit, index) => [unit, index]));

  const yAxis = (units.length ? units : [""]).map((unit, index) => ({
    type: "value" as const,
    name: unit || "Value",
    nameTextStyle: { color: "#7f8797" },
    nameLocation: "middle" as const,
    nameGap: 38,
    position: "right" as const,
    offset: index * 48,
    axisLabel: { color: "#838a99" },
    axisLine: { show: true, lineStyle: { color: "#454b58" } },
    splitLine: index === 0 ? { lineStyle: { color: "#282c35" } } : { show: false },
  }));

  return {
    option: {
      backgroundColor: "transparent",
      animation: false,
      color: SERIES_COLORS,
      tooltip: { trigger: "axis", backgroundColor: "#191c23", borderColor: "#353a45", textStyle: { color: "#edf0f5" } },
      legend: { top: 8, textStyle: { color: "#929aaa" } },
      grid: { left: 64, right: 34 + Math.max(0, units.length - 1) * 48, top: 48, bottom: 56, containLabel: true },
      xAxis: {
        type: "value",
        name: getIndependentVariableLabel(run?.tool_id),
        nameLocation: "middle",
        nameGap: 34,
        nameTextStyle: { color: "#7f8797" },
        axisLabel: { color: "#838a99" },
        splitLine: { lineStyle: { color: "#282c35" } },
      },
      yAxis,
      series: signals.map((signal, index) => ({
        name: signal.unit ? `${signal.label} (${signal.unit})` : signal.label,
        type: "line" as const,
        yAxisIndex: unitIndex.get(signal.unit) ?? 0,
        showSymbol: false,
        smooth: false,
        connectNulls: false,
        lineStyle: { width: 2 },
        data: signal.points,
        itemStyle: { color: SERIES_COLORS[index % SERIES_COLORS.length] },
      })),
    },
    signalCount: inputSignals.length,
    seriesCount: signals.length,
    sampleCount: signals.reduce((total, signal) => total + signal.sampleCount, 0),
  };
}
