import { useCallback, useEffect, useState } from "react";
import { Activity } from "lucide-react";
import { NumericField } from "../components/NumericField";
import type { RegisterRunHandler, RunHandler } from "../types";

export function ExperimentPanel({ runEngine, registerRun }: { runEngine: RunHandler; registerRun: (tool: string, handler: () => void) => void }) {
  const [low, setLow] = useState(15);
  const [high, setHigh] = useState(45);
  const [samples, setSamples] = useState(8);
  const [target, setTarget] = useState(10);
  const execute = useCallback(() => { void runEngine({ tool: "experiment", params: { speed_min: low, speed_max: high, samples, minimum_apogee: target, angle: 45 } }); }, [high, low, registerRun, runEngine, samples, target]);
  useEffect(() => registerRun("experiment", execute), [execute, registerRun]);
  return <div className="tool-page"><div className="tool-heading"><div><div className="eyebrow">DESIGN EXPLORATION</div><h1>Experiment Lab</h1><p>Run a parameter sweep and check an engineering requirement.</p></div><button className="primary-button" onClick={execute}><Activity size={14} />Run sweep</button></div>
    <div className="experiment-card"><div className="card-title">LAUNCH-SPEED EXPERIMENT</div><div className="experiment-fields"><NumericField label="Speed min" unit="m/s" value={low} onChange={setLow} /><NumericField label="Speed max" unit="m/s" value={high} onChange={setHigh} /><NumericField label="Sample count" unit="runs" value={samples} onChange={value => { if (Number.isFinite(value)) setSamples(Math.max(2, Math.min(100, Math.round(value)))); }} /><NumericField label="Minimum apogee" unit="m" value={target} onChange={setTarget} /></div><div className="subsystem-note">Deterministic, evenly spaced launch-speed sweep at a fixed 45° angle. Apogee values are checked against the minimum requirement (equality passes).</div></div>
  </div>;
}
