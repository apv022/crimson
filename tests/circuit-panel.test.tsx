// @vitest-environment jsdom
import { createEvent, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CircuitPanel } from "../renderer/src/panels/CircuitPanel";

vi.mock("@xyflow/react", async () => {
  const React = await import("react");
  const pass = () => null;
  return {
    ReactFlowProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
    useReactFlow: () => ({ screenToFlowPosition: (position: { x: number; y: number }) => position }),
    ReactFlow: ({ nodes, edges, onNodeClick, onConnect, onEdgesChange }: any) => <div data-testid="react-flow">
      {nodes.map((node: any) => <button key={node.id} aria-label={`Select ${node.id}`} data-position={`${node.position.x},${node.position.y}`} onClick={event => onNodeClick?.(event, node)}>{node.id}</button>)}
      {nodes.filter((node: any) => node.type === "circuitPart").map((node: any) => <button key={`wire-${node.id}`} onClick={() => onConnect?.({ source: node.id, sourceHandle: "n1-out", target: "circuit-ground", targetHandle: "ground-in" })}>Wire {node.id} to GND</button>)}
      {edges.map((edge: any) => <button key={edge.id} aria-label={`Disconnect ${edge.id}`} onClick={() => onEdgesChange?.([{ type: "remove", id: edge.id }])}>Wire</button>)}
    </div>,
    Background: pass,
    Controls: pass,
    MiniMap: pass,
    Handle: pass,
    Position: { Left: "left", Right: "right", Top: "top" },
    ConnectionLineType: { SmoothStep: "smoothstep" },
    addEdge: (edge: any, edges: any[]) => [...edges, edge],
    applyEdgeChanges: (changes: any[], edges: any[]) => edges.filter(edge => !changes.some(change => change.type === "remove" && change.id === edge.id)),
    applyNodeChanges: (changes: any[], nodes: any[]) => nodes.filter(node => !changes.some(change => change.type === "remove" && change.id === node.id)),
  };
});

describe("Circuit Studio UI", () => {
  const runEngine = vi.fn();
  const registerRun = vi.fn();
  const saveCircuit = vi.fn().mockResolvedValue("/tmp/circuit.json");

  beforeEach(() => {
    vi.clearAllMocks();
    Object.defineProperty(window, "crimson", { configurable: true, value: { saveCircuit } });
  });

  it("selects parts, adds/removes components, and connects a terminal to ground", async () => {
    render(<CircuitPanel runEngine={runEngine} registerRun={registerRun} />);
    fireEvent.click(screen.getByRole("button", { name: "Select C1" }));
    expect(screen.getByText("C1 · C PROPERTIES")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Add R" }));
    expect(screen.getByText("R2 · R PROPERTIES")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Remove R2" }));
    expect(screen.queryByRole("button", { name: "Select R2" })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Wire R1 to GND" }));
    await waitFor(() => expect(screen.getAllByText("0").length).toBeGreaterThan(0));
  });

  it("places a palette part at the mouse drop point", () => {
    const { getByTestId } = render(<CircuitPanel runEngine={runEngine} registerRun={registerRun} />);
    const target = getByTestId("react-flow");
    const event = createEvent.drop(target, { dataTransfer: { getData: () => "C", dropEffect: "", setData: vi.fn(), effectAllowed: "copy" } });
    Object.defineProperty(event, "clientX", { value: 310 });
    Object.defineProperty(event, "clientY", { value: 170 });
    fireEvent(target, event);
    expect(screen.getByText("C2 · C PROPERTIES")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Select C2" }).getAttribute("data-position")).toBe("310,170");
  });

  it("imports a CircuitDesign JSON, exports the canonical model, and keeps the run IPC contract", async () => {
    const { container } = render(<CircuitPanel runEngine={runEngine} registerRun={registerRun} />);
    const file = new File(["{}"], "test.json", { type: "application/json" });
    Object.defineProperty(file, "text", { value: async () => JSON.stringify({ components: [{ ref: "R9", kind: "R", n1: "in", n2: "0", value: 220 }], duration: 0.5, timeStep: 0.001 }) });
    const input = container.querySelector('input[type="file"]')!;
    fireEvent.change(input, { target: { files: [file] } });
    await screen.findByText("R9 · R PROPERTIES");
    fireEvent.click(screen.getByRole("button", { name: "Save schematic JSON" }));
    await waitFor(() => expect(saveCircuit).toHaveBeenCalledWith({
      components: [{ ref: "R9", kind: "R", n1: "in", n2: "0", value: 220 }],
      duration: 0.5,
      timeStep: 0.001,
      format: "json",
    }));
    fireEvent.click(screen.getByRole("button", { name: /Run ngspice/ }));
    expect(runEngine).toHaveBeenCalledWith({ tool: "circuit", params: { components: [{ ref: "R9", kind: "R", n1: "in", n2: "0", value: 220 }], duration: 0.5, timeStep: 0.001 } });
  });
});
