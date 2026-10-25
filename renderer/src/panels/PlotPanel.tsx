import { useMemo } from "react";
import ReactECharts from "echarts-for-react";
import { Waves } from "lucide-react";
import styles from "./PlotPanel.module.css";
import { buildPlotData } from "./plotData";

export function PlotPanel({ runs }: { runs: CrimsonRun[] }) {
  const latest = runs[0];
  const plot = useMemo(() => buildPlotData(latest), [latest]);
  const hasSignals = plot.seriesCount > 0;
  return <div className="tool-page plot-page"><div className="tool-heading"><div><div className="eyebrow">DATA & VISUALIZATION</div><h1>Plot / Signal Viewer</h1><p>Overlay signals from the latest run; each unit uses its own value axis.</p></div><span className="pill">{latest?.title || "Waiting for data"}</span></div>
    {latest?.tool_id === "experiment-lab" && <p className={styles.plotNotice}>The sweep's launch speed is plotted on the independent axis.</p>}
    <div className="chart-card">{hasSignals ? <ReactECharts option={plot.option} style={{ height: "100%", minHeight: 340 }} notMerge /> : <div className={styles.plotEmpty}><Waves size={28} /><span>{plot.signalCount ? "No valid signal samples to plot. Check the run data." : "Run a simulation or import a CSV signal to see it here."}</span></div>}</div>
    {latest && <div className={styles.plotSummary} role="status">Run {latest.run_id || "—"} · {plot.seriesCount} of {plot.signalCount} signals plotted · {plot.sampleCount} valid samples</div>}
  </div>;
}
