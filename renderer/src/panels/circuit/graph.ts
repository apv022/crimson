import type { Edge, Node } from "@xyflow/react";
import type { CircuitDesign, CircuitKind, CircuitPart } from "../../circuit";

export const GROUND_NODE_ID = "circuit-ground";
export type CircuitNodeData = { part: CircuitPart };
export type GroundNodeData = { label: "GND" };
export type CircuitGraphNode = Node<CircuitNodeData, "circuitPart">;
export type GroundGraphNode = Node<GroundNodeData, "circuitGround">;
export type CircuitGraphEdge = Edge;
export type CircuitGraphNodeUnion = CircuitGraphNode | GroundGraphNode;

export type CircuitGraph = { nodes: CircuitGraphNodeUnion[]; edges: CircuitGraphEdge[] };

const endpoint = (nodeId: string, handle: string | null | undefined) =>
  nodeId === GROUND_NODE_ID ? GROUND_NODE_ID : `${nodeId}:${(handle ?? "").split("-")[0]}`;

const terminalId = (ref: string, terminal: "n1" | "n2") => `${ref}:${terminal}`;

/** Convert terminal node names into a displayable graph. The graph is only a canvas representation. */
export function circuitDesignToGraph(design: CircuitDesign): CircuitGraph {
  const nodes: CircuitGraphNodeUnion[] = design.components.map((part, index) => ({
    id: part.ref,
    type: "circuitPart",
    position: { x: 70 + (index % 4) * 210, y: 80 + Math.floor(index / 4) * 155 },
    data: { part: { ...part } },
  }));
  nodes.push({ id: GROUND_NODE_ID, type: "circuitGround", position: { x: 70, y: 360 }, data: { label: "GND" } });

  const byNet = new Map<string, string[]>();
  for (const part of design.components) {
    for (const terminal of ["n1", "n2"] as const) {
      const net = part[terminal];
      const id = terminalId(part.ref, terminal);
      byNet.set(net, [...(byNet.get(net) ?? []), id]);
    }
  }
  const edges: CircuitGraphEdge[] = [];
  for (const [net, terminals] of byNet) {
    if (net === "0") {
      for (const [index, id] of terminals.entries()) {
        edges.push({ id: `wire-ground-${index}-${id}`, source: GROUND_NODE_ID, sourceHandle: "ground-out", target: id.split(":")[0], targetHandle: `${id.split(":")[1]}-in`, type: "smoothstep" });
      }
      continue;
    }
    const [anchor, ...rest] = terminals;
    for (const [index, id] of rest.entries()) {
      const [source, sourceHandle] = anchor.split(":");
      const [target, targetHandle] = id.split(":");
      edges.push({ id: `wire-${net}-${index}`, source, sourceHandle: `${sourceHandle}-out`, target, targetHandle: `${targetHandle}-in`, type: "smoothstep" });
    }
  }
  return { nodes, edges };
}

/** Return a solver design from the wire-connected terminal groups. Component positions/edges never enter the netlist. */
export function circuitGraphToDesign(graph: CircuitGraph, settings: Pick<CircuitDesign, "duration" | "timeStep">): CircuitDesign {
  const componentNodes = graph.nodes.filter((node): node is CircuitGraphNode => node.type === "circuitPart");
  const parent = new Map<string, string>();
  const ensure = (id: string) => { if (!parent.has(id)) parent.set(id, id); };
  const find = (id: string): string => {
    ensure(id);
    const root = parent.get(id)!;
    if (root !== id) parent.set(id, find(root));
    return parent.get(id)!;
  };
  const union = (left: string, right: string) => {
    const a = find(left); const b = find(right);
    if (a !== b) parent.set(b, a);
  };

  for (const node of componentNodes) {
    ensure(terminalId(node.data.part.ref, "n1"));
    ensure(terminalId(node.data.part.ref, "n2"));
  }
  if (graph.nodes.some(node => node.id === GROUND_NODE_ID)) ensure(GROUND_NODE_ID);
  for (const edge of graph.edges) {
    union(endpoint(edge.source, edge.sourceHandle), endpoint(edge.target, edge.targetHandle));
  }

  const groups = new Map<string, { terminals: Array<{ ref: string; terminal: "n1" | "n2"; previousName: string }>; grounded: boolean }>();
  for (const node of componentNodes) {
    for (const terminal of ["n1", "n2"] as const) {
      const root = find(terminalId(node.data.part.ref, terminal));
      const group = groups.get(root) ?? { terminals: [], grounded: root === find(GROUND_NODE_ID) && parent.has(GROUND_NODE_ID) };
      group.terminals.push({ ref: node.data.part.ref, terminal, previousName: node.data.part[terminal] });
      groups.set(root, group);
    }
  }

  const usedNames = new Set<string>();
  const assigned = new Map<string, string>();
  let nextNode = 1;
  for (const [root, group] of groups) {
    if (group.grounded) { assigned.set(root, "0"); continue; }
    const preferred = group.terminals.map(item => item.previousName).find(name => name && name !== "0" && !usedNames.has(name));
    if (preferred) {
      assigned.set(root, preferred);
      usedNames.add(preferred);
    } else {
      let name: string;
      do { name = `n${nextNode++}`; } while (name === "0" || usedNames.has(name));
      assigned.set(root, name);
      usedNames.add(name);
    }
  }

  const components = componentNodes.map(node => {
    const part = node.data.part;
    return {
      ...part,
      n1: assigned.get(find(terminalId(part.ref, "n1")))!,
      n2: assigned.get(find(terminalId(part.ref, "n2")))!,
    };
  });
  return { components, duration: settings.duration, timeStep: settings.timeStep };
}

/** Update terminal labels after a topology edit so later wire removals split nets cleanly. */
export function reconcileCircuitGraph(graph: CircuitGraph, settings: Pick<CircuitDesign, "duration" | "timeStep">): CircuitGraph {
  const design = circuitGraphToDesign(graph, settings);
  const parts = new Map(design.components.map(part => [part.ref, part]));
  return {
    ...graph,
    nodes: graph.nodes.map(node => node.type === "circuitPart" ? { ...node, data: { part: parts.get(node.data.part.ref)! } } : node),
  };
}

export function makeCircuitPart(kind: Exclude<CircuitKind, "V">, components: CircuitPart[]): CircuitPart {
  let index = 1;
  while (components.some(part => part.ref === `${kind}${index}`)) index += 1;
  const ref = `${kind}${index}`;
  const used = new Set(components.flatMap(part => [part.n1, part.n2]));
  let nodeIndex = 1;
  while (used.has(`n${nodeIndex}`) || used.has(`n${nodeIndex + 1}`)) nodeIndex += 1;
  return { ref, kind, n1: `n${nodeIndex}`, n2: `n${nodeIndex + 1}`, value: kind === "R" ? 100 : kind === "L" ? 0.01 : 0.000001 };
}
