import { useCallback, useEffect, useRef, useState, type ChangeEvent } from "react";
import { CircuitBoard, Play } from "lucide-react";
import { ReactFlowProvider } from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import { NumericField } from "../components/NumericField";
import type { XYPosition } from "@xyflow/react";
import { CircuitDesign, CircuitKind, CircuitPart, DEFAULT_CIRCUIT, importCircuitText } from "../circuit";
import type { RunHandler } from "../types";
import { CircuitCanvas } from "./circuit/CircuitCanvas";
import { circuitDesignToGraph, circuitGraphToDesign, makeCircuitPart, reconcileCircuitGraph, type CircuitGraph } from "./circuit/graph";
import styles from "./circuit/CircuitCanvas.module.css";

const initialDesign = (): CircuitDesign => ({
  ...DEFAULT_CIRCUIT,
  components: DEFAULT_CIRCUIT.components.map(part => ({ ...part })),
});

export function CircuitPanel({ runEngine, registerRun }: { runEngine: RunHandler; registerRun: (tool: string, handler: () => void) => void }) {
  const [settings, setSettings] = useState(() => ({ duration: DEFAULT_CIRCUIT.duration, timeStep: DEFAULT_CIRCUIT.timeStep }));
  const [graph, setGraph] = useState<CircuitGraph>(() => circuitDesignToGraph(initialDesign()));
  const [selectedRef, setSelectedRef] = useState("R1");
  const [notice, setNotice] = useState("Select a part or drag a wire between terminals to edit the circuit.");
  const fileInput = useRef<HTMLInputElement>(null);
  const design = circuitGraphToDesign(graph, settings);
  const selected = design.components.find(part => part.ref === selectedRef);

  const execute = useCallback(() => {
    void runEngine({ tool: "circuit", params: { components: design.components, duration: design.duration, timeStep: design.timeStep } });
    setNotice("Sent schematic to ngspice. See Console and Plot / Signal for results.");
  }, [design, runEngine]);
  useEffect(() => registerRun("circuit", execute), [execute, registerRun]);

  const updatePart = (ref: string, patch: Partial<CircuitPart>) => {
    setGraph(current => ({
      ...current,
      nodes: current.nodes.map(node => node.type === "circuitPart" && node.id === ref
        ? { ...node, data: { part: { ...node.data.part, ...patch } } }
        : node),
    }));
  };

  const updateTopology = (next: CircuitGraph) => {
    setGraph(reconcileCircuitGraph(next, settings));
    const componentIds = new Set(next.nodes.filter(node => node.type === "circuitPart").map(node => node.id));
    if (selectedRef && !componentIds.has(selectedRef)) setSelectedRef("");
  };

  const addPart = (kind: Exclude<CircuitKind, "V">, placement?: XYPosition) => {
    const part = makeCircuitPart(kind, design.components);
    const componentCount = graph.nodes.filter(node => node.type === "circuitPart").length;
    setGraph(current => ({
      ...current,
      nodes: [...current.nodes, {
        id: part.ref,
        type: "circuitPart" as const,
        position: placement ?? { x: 70 + (componentCount % 4) * 210, y: 80 + Math.floor(componentCount / 4) * 155 },
        data: { part },
      }],
    }));
    setSelectedRef(part.ref);
    setNotice(`Added ${part.ref}. Drag its terminals to connect it to the circuit.`);
  };

  const removePart = (ref: string) => {
    const nodes = graph.nodes.filter(node => node.id !== ref);
    const edges = graph.edges.filter(edge => edge.source !== ref && edge.target !== ref);
    const next = reconcileCircuitGraph({ nodes, edges }, settings);
    setGraph(next);
    setSelectedRef(next.nodes.find(node => node.type === "circuitPart")?.id ?? "");
    setNotice(`Removed ${ref}; disconnected terminal groups received separate node names.`);
  };

  const importFile = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    if (!file) return;
    try {
      const imported = importCircuitText(await file.text(), file.name);
      setSettings({ duration: imported.duration, timeStep: imported.timeStep });
      setGraph(circuitDesignToGraph(imported));
      setSelectedRef(imported.components[0]?.ref ?? "");
      setNotice(`Imported ${file.name} (${imported.components.length} components).`);
    } catch (error) {
      setNotice(`Import failed: ${error instanceof Error ? error.message : String(error)}`);
    } finally {
      event.target.value = "";
    }
  };

  const saveCircuit = async (format: "spice" | "json") => {
    try {
      const path = await window.crimson.saveCircuit({ ...design, format });
      if (path) setNotice(`Saved ${path}`);
    } catch (error) {
      setNotice(`Export failed: ${error instanceof Error ? error.message : String(error)}`);
    }
  };

  return <div className="tool-page">
    <div className="tool-heading">
      <div><div className="eyebrow">ELECTRONICS · NGSPICE</div><h1>Circuit Studio</h1><p>Arrange components, connect terminals, and run a transient analysis.</p></div>
      <button className="primary-button" onClick={execute}><Play size={14} />Run ngspice</button>
    </div>
    <div className="circuit-toolbar">
      <button className="secondary-button" onClick={() => fileInput.current?.click()}>Import .cir / JSON</button>
      <input ref={fileInput} hidden type="file" accept=".cir,.sp,.spice,.json,text/plain,application/json" onChange={importFile} />
      <button className="secondary-button" onClick={() => void saveCircuit("spice")}>Export .cir</button>
      <button className="secondary-button" onClick={() => void saveCircuit("json")}>Save schematic JSON</button>
      <div className="toolbar-spacer" />
      <span className="muted">Canvas: pan · zoom · drag · connect</span>
    </div>
    <div className="circuit-layout">
      <div className={styles.editorColumn}>
        <ReactFlowProvider>
          <CircuitCanvas
            graph={graph}
            selectedRef={selectedRef}
            onGraphChange={updateTopology}
            onSelect={setSelectedRef}
            onAdd={addPart}
            onDeleteEdge={edgeId => updateTopology({ ...graph, edges: graph.edges.filter(edge => edge.id !== edgeId) })}
            onDeleteSelection={() => { if (selected) removePart(selected.ref); }}
          />
        </ReactFlowProvider>
        <div className="tool-footnote">Supported elements: independent V source, R, L, C. Transient analysis uses ngspice subprocess; arbitrary SPICE devices/models are not yet supported.</div>
      </div>
      <div className={`control-card ${styles.inspector}`}>
        <div className="card-title">{selected ? `${selected.ref} · ${selected.kind} PROPERTIES` : "NO COMPONENT SELECTED"}</div>
        {selected && <>
          <div className={styles.terminalRow}><span>Positive terminal</span><code>{selected.n1}</code></div>
          <div className={styles.terminalRow}><span>Negative terminal</span><code>{selected.n2}</code></div>
          <NumericField label="Value" unit={selected.kind === "R" ? "Ω" : selected.kind === "L" ? "H" : selected.kind === "C" ? "F" : "V"} value={selected.value} onChange={value => updatePart(selected.ref, { value })} />
          {selected.kind === "V" && <label className="numeric-field"><span>Source waveform</span><select value={selected.sourceMode ?? "step"} onChange={event => updatePart(selected.ref, { sourceMode: event.target.value as "dc" | "step" })}><option value="step">Step pulse</option><option value="dc">DC operating point</option></select></label>}
          <button className="text-button remove-component" onClick={() => removePart(selected.ref)}>Remove {selected.ref}</button>
        </>}
        <div className="inspector-divider" />
        <div className="card-title">TRANSIENT ANALYSIS</div>
        <NumericField label="Stop time" unit="s" value={settings.duration} onChange={duration => setSettings(current => ({ ...current, duration }))} />
        <NumericField label="Output step" unit="s" value={settings.timeStep} onChange={timeStep => setSettings(current => ({ ...current, timeStep }))} />
        <div className="subsystem-note">ngspice must be available on PATH or set with NGSPICE_PATH. Output is normalized to SignalSeries.</div>
      </div>
    </div>
    <div className="tool-footnote circuit-status">{notice}</div>
  </div>;
}
