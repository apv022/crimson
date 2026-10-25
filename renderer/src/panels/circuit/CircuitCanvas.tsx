import { memo, useCallback, useMemo, type DragEvent } from "react";
import {
  addEdge,
  applyEdgeChanges,
  applyNodeChanges,
  Background,
  ConnectionLineType,
  Controls,
  Handle,
  MiniMap,
  Position,
  ReactFlow,
  useReactFlow,
  type Connection,
  type EdgeChange,
  type NodeChange,
  type NodeProps,
  type XYPosition,
} from "@xyflow/react";
import { CircuitBoard, Minus, Plus } from "lucide-react";
import type { CircuitKind } from "../../circuit";
import { circuitGraphToDesign, GROUND_NODE_ID, type CircuitGraph, type CircuitGraphEdge, type CircuitGraphNode, type CircuitGraphNodeUnion, type GroundGraphNode } from "./graph";
import styles from "./CircuitCanvas.module.css";

type Props = {
  graph: CircuitGraph;
  selectedRef: string;
  onGraphChange: (graph: CircuitGraph) => void;
  onSelect: (ref: string) => void;
  onAdd: (kind: Exclude<CircuitKind, "V">, position?: XYPosition) => void;
  onDeleteEdge: (edgeId: string) => void;
  onDeleteSelection: () => void;
};

function TerminalHandles({ terminal, position }: { terminal: "n1" | "n2"; position: Position }) {
  const isLeft = position === Position.Left;
  return <>
    <Handle id={`${terminal}-out`} type="source" position={position} className={`${styles.handle} ${isLeft ? styles.leftHandle : styles.rightHandle} ${styles.outHandle}`} />
    <Handle id={`${terminal}-in`} type="target" position={position} className={`${styles.handle} ${isLeft ? styles.leftHandle : styles.rightHandle} ${styles.inHandle}`} />
  </>;
}

const CircuitPartNode = memo(function CircuitPartNode({ data, selected }: NodeProps<CircuitGraphNode>) {
  const { part } = data;
  const unit = part.kind === "R" ? "Ω" : part.kind === "L" ? "H" : part.kind === "C" ? "F" : "V";
  return <div className={`${styles.partNode} ${selected ? styles.selected : ""}`}>
    <TerminalHandles terminal="n1" position={Position.Left} />
    <TerminalHandles terminal="n2" position={Position.Right} />
    <span className={`${styles.symbol} ${styles[`symbol${part.kind}`]}`}>{part.kind === "V" ? "V~" : part.kind}</span>
    <strong>{part.ref}</strong>
    <span className={styles.value}>{part.value} {unit}</span>
    <span className={styles.netNames}>{part.n1} · {part.n2}</span>
  </div>;
});

const GroundNode = memo(function GroundNode(_props: NodeProps<GroundGraphNode>) {
  return <div className={styles.groundNode}>
    <Handle id="ground-out" type="source" position={Position.Top} className={`${styles.groundHandle} ${styles.groundOut}`} />
    <Handle id="ground-in" type="target" position={Position.Top} className={`${styles.groundHandle} ${styles.groundIn}`} />
    <span className={styles.groundSymbol}>⏚</span><strong>GND · 0</strong>
  </div>;
});

const nodeTypes = { circuitPart: CircuitPartNode, circuitGround: GroundNode };

export function CircuitCanvas({ graph, selectedRef, onGraphChange, onSelect, onAdd, onDeleteEdge, onDeleteSelection }: Props) {
  const { screenToFlowPosition } = useReactFlow();
  const selectedNodes = useMemo(() => graph.nodes.map(node => ({ ...node, selected: node.id === selectedRef })), [graph.nodes, selectedRef]);
  const onNodesChange = useCallback((changes: NodeChange<CircuitGraphNodeUnion>[]) => {
    const nodes = applyNodeChanges(changes, graph.nodes) as CircuitGraphNodeUnion[];
    const removed = new Set(changes.filter(change => change.type === "remove").map(change => change.id));
    const edges = removed.size ? graph.edges.filter(edge => !removed.has(edge.source) && !removed.has(edge.target)) : graph.edges;
    onGraphChange({ ...graph, nodes, edges });
  }, [graph, onGraphChange]);
  const onEdgesChange = useCallback((changes: EdgeChange<CircuitGraphEdge>[]) => {
    const edges = applyEdgeChanges(changes, graph.edges) as CircuitGraphEdge[];
    onGraphChange({ ...graph, edges });
  }, [graph, onGraphChange]);
  const onConnect = useCallback((connection: Connection) => {
    if (!connection.source || !connection.target || !connection.sourceHandle || !connection.targetHandle) return;
    const edge: CircuitGraphEdge = {
      ...connection,
      id: `wire-${crypto.randomUUID()}`,
      type: "smoothstep",
      animated: false,
      style: { stroke: "#49d5bd", strokeWidth: 2 },
    };
    onGraphChange({ ...graph, edges: addEdge(edge, graph.edges) });
  }, [graph, onGraphChange]);
  const design = circuitGraphToDesign(graph, { duration: 0, timeStep: 0 });
  const handleDrop = (event: DragEvent<HTMLDivElement>) => {
    event.preventDefault();
    const kind = event.dataTransfer.getData("application/crimson-circuit-kind");
    if (kind === "R" || kind === "L" || kind === "C") {
      onAdd(kind, screenToFlowPosition({ x: event.clientX, y: event.clientY }));
    }
  };

  return <section className={styles.canvasShell} aria-label="Circuit canvas">
    <div className={styles.canvasToolbar}>
      <div className={styles.canvasTitle}><CircuitBoard size={15} /> SCHEMATIC <span>{design.components.length} PARTS</span></div>
      <div className={styles.palette} aria-label="Component palette">
        {(["R", "L", "C"] as const).map(kind => <button type="button" key={kind} draggable onDragStart={event => {
          event.dataTransfer.setData("application/crimson-circuit-kind", kind);
          event.dataTransfer.effectAllowed = "copy";
        }} onClick={() => onAdd(kind)} aria-label={`Add ${kind}`} title={`Add ${kind}; drag onto the canvas to position`}><Plus size={12} />{kind}</button>)}
      </div>
      <span className={styles.toolbarHint}>Drag parts · drag between terminals to wire · scroll to zoom</span>
      <button type="button" className={styles.deleteButton} onClick={onDeleteSelection} disabled={!selectedRef} title="Remove selected component"><Minus size={13} />Remove</button>
    </div>
    <div className={styles.flowFrame} onDragOver={event => { event.preventDefault(); event.dataTransfer.dropEffect = "copy"; }} onDrop={handleDrop}>
      <ReactFlow
        nodes={selectedNodes}
        edges={graph.edges}
        nodeTypes={nodeTypes}
        onNodesChange={onNodesChange}
        onEdgesChange={onEdgesChange}
        onConnect={onConnect}
        onNodeClick={(_event, node) => { if (node.id !== GROUND_NODE_ID) onSelect(node.id); }}
        onPaneClick={() => onSelect("")}
        onEdgeDoubleClick={(_event, edge) => onDeleteEdge(edge.id)}
        onSelectionChange={({ nodes }) => {
          const component = nodes.find(node => node.id !== GROUND_NODE_ID);
          if (component && component.id !== selectedRef) onSelect(component.id);
        }}
        deleteKeyCode={["Backspace", "Delete"]}
        connectionLineType={ConnectionLineType.SmoothStep}
        fitView
        fitViewOptions={{ padding: 0.24 }}
        minZoom={0.25}
        maxZoom={2}
        snapToGrid
        snapGrid={[20, 20]}
        nodesConnectable
        edgesFocusable
        proOptions={{ hideAttribution: true }}
      >
        <Background color="#333844" gap={20} size={1} />
        <Controls showInteractive={false} />
        <MiniMap pannable zoomable nodeColor={node => node.id === GROUND_NODE_ID ? "#e4bd62" : "#596272"} />
      </ReactFlow>
    </div>
    <div className={styles.canvasFooter}><span><i />Wire topology is converted to terminal names; <code>0</code> is ground.</span><span>Double-click a wire or select it and press Delete to disconnect.</span></div>
  </section>;
}
