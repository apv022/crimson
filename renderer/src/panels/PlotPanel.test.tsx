/** @vitest-environment jsdom */
import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { PlotPanel } from "./PlotPanel";
import { buildPlotData } from "./plotData";

vi.mock("echarts-for-react", () => ({
  default: ({ option }: { option: unknown }) => <div data-testid="plot-option">{JSON.stringify(option)}</div>,
}));

function optionOf(plot: ReturnType<typeof buildPlotData>) {
  return plot.option as {
    xAxis: { name: string };
    yAxis: Array<{ name: string }>;
    series: Array<{ name: string; yAxisIndex: number; data: Array<[number | null, number | null]> }>;
  };
}

describe("buildPlotData", () => {
  it("returns an empty, safe option for absent or malformed signal containers", () => {
    expect(buildPlotData(undefined).seriesCount).toBe(0);
    const malformed = buildPlotData({ signals: "not signals" } as unknown as CrimsonRun);
    expect(malformed.signalCount).toBe(0);
    expect(malformed.seriesCount).toBe(0);
  });

  it("keeps only aligned finite samples and breaks lines at non-finite values", () => {
    const plot = buildPlotData({ signals: [{
      label: "position",
      unit: "m",
      time: [0, 1, Number.NaN, 3, 4],
      values: [2, Number.POSITIVE_INFINITY, 4, 5],
    }] } as CrimsonRun);

    expect(plot.seriesCount).toBe(1);
    expect(plot.sampleCount).toBe(2);
    expect(optionOf(plot).series[0].data).toEqual([[0, 2], [1, null], [null, 4], [3, 5]]);
  });

  it("groups each signal by unit and labels experiment speed as the independent variable", () => {
    const plot = buildPlotData({
      tool_id: "experiment-lab",
      signals: [
        { label: "apogee", unit: "m", time: [10, 20], values: [4, 8] },
        { label: "threshold", unit: "m", time: [10, 20], values: [5, 5] },
        { label: "vertical speed", unit: "m/s", time: [10, 20], values: [3, 1] },
      ],
    } as CrimsonRun);
    const option = optionOf(plot);

    expect(option.xAxis.name).toBe("Launch speed (m/s)");
    expect(option.yAxis.map(axis => axis.name)).toEqual(["m", "m/s"]);
    expect(option.series.map(series => series.yAxisIndex)).toEqual([0, 0, 1]);
  });
});

describe("PlotPanel", () => {
  it("explains the experiment sweep axis and shows plotted sample counts", () => {
    render(<PlotPanel runs={[{
      ok: true,
      tool_id: "experiment-lab",
      title: "Launch-speed sweep",
      run_id: "run-1",
      signals: [{ label: "apogee", unit: "m", time: [10, 20], values: [4, 8] }],
    }]} />);

    expect(screen.getByText("The sweep's launch speed is plotted on the independent axis.")).toBeTruthy();
    expect(screen.getByRole("status").textContent).toContain("1 of 1 signals plotted · 2 valid samples");
    expect(screen.getByTestId("plot-option").textContent).toContain("Launch speed (m/s)");
  });

  it("shows a clear empty state when all signal data is invalid", () => {
    render(<PlotPanel runs={[{
      ok: true,
      title: "Bad input",
      signals: [{ label: "broken", unit: "m", time: [Number.NaN], values: [1] }],
    }]} />);

    expect(screen.getByText("No valid signal samples to plot. Check the run data.")).toBeTruthy();
    expect(screen.queryByTestId("plot-option")).toBeNull();
  });
});
