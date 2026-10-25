import { describe, expect, it } from "vitest";
import { DEFAULT_CIRCUIT, importCircuitText } from "../renderer/src/circuit";
import { circuitDesignToGraph, circuitGraphToDesign, makeCircuitPart, reconcileCircuitGraph } from "../renderer/src/panels/circuit/graph";

describe("CircuitDesign and canvas graph conversion", () => {
  it("round-trips components, node names, ground, and transient settings", () => {
    const graph = circuitDesignToGraph(DEFAULT_CIRCUIT);
    const design = circuitGraphToDesign(graph, DEFAULT_CIRCUIT);
    expect(design).toEqual(DEFAULT_CIRCUIT);
    expect(graph.nodes.some(node => node.id === "circuit-ground")).toBe(true);
    expect(graph.edges.length).toBeGreaterThan(0);
  });

  it("maps a new wire into an existing net and maps a wire to ground to node 0", () => {
    const source = circuitDesignToGraph({
      duration: 1,
      timeStep: 0.01,
      components: [
        { ref: "R1", kind: "R", n1: "a", n2: "b", value: 10 },
        { ref: "C1", kind: "C", n1: "c", n2: "d", value: 0.001 },
      ],
    });
    source.edges.push(
      { id: "wire-a-c", source: "R1", sourceHandle: "n2-out", target: "C1", targetHandle: "n1-in" },
      { id: "wire-c-ground", source: "circuit-ground", sourceHandle: "ground-out", target: "C1", targetHandle: "n2-in" },
    );
    const result = circuitGraphToDesign(source, { duration: 1, timeStep: 0.01 });
    expect(result.components[0].n2).toBe(result.components[1].n1);
    expect(result.components[1].n2).toBe("0");
  });

  it("disconnecting a wire splits a former net instead of keeping stale topology", () => {
    const graph = circuitDesignToGraph({
      duration: 1,
      timeStep: 0.01,
      components: [
        { ref: "R1", kind: "R", n1: "shared", n2: "0", value: 10 },
        { ref: "C1", kind: "C", n1: "shared", n2: "0", value: 0.001 },
      ],
    });
    const disconnected = reconcileCircuitGraph({ ...graph, edges: graph.edges.filter(edge => edge.id !== "wire-shared-0") }, { duration: 1, timeStep: 0.01 });
    const design = circuitGraphToDesign(disconnected, { duration: 1, timeStep: 0.01 });
    expect(design.components[0].n1).not.toBe(design.components[1].n1);
    expect(design.components[0].n2).toBe("0");
    expect(design.components[1].n2).toBe("0");
  });

  it("preserves native CircuitDesign on import and supports add/remove graph operations", () => {
    const imported = importCircuitText("V1 in 0 DC 5\nR1 in out 1k\nC1 out 0 4.7u\n.tran 10u 2m", "sample.cir");
    const graph = circuitDesignToGraph(imported);
    expect(circuitGraphToDesign(graph, imported)).toEqual(imported);
    const part = makeCircuitPart("L", imported.components);
    const withPart = { ...graph, nodes: [...graph.nodes, { id: part.ref, type: "circuitPart" as const, position: { x: 400, y: 300 }, data: { part } }] };
    expect(circuitGraphToDesign(withPart, imported).components).toHaveLength(4);
    const removed = reconcileCircuitGraph({ ...withPart, nodes: withPart.nodes.filter(node => node.id !== part.ref) }, imported);
    expect(circuitGraphToDesign(removed, imported)).toEqual(imported);
  });
});
