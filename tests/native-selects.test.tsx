/** @vitest-environment jsdom */
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { DEFAULT_SETTINGS } from "../renderer/src/app/settings";
import { SettingsDialog } from "../renderer/src/components/SettingsDialog";
import { CircuitPanel } from "../renderer/src/panels/CircuitPanel";
import { CadModelerPanel } from "../renderer/src/panels/CadModelerPanel";
import { createCadPart, emptyCadModel } from "../renderer/src/panels/cad/model";
import { PhysicsPanel } from "../renderer/src/panels/PhysicsPanel";

vi.mock("@xyflow/react", async () => {
  const React = await import("react");
  const pass = () => null;
  return {
    ReactFlowProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
    useReactFlow: () => ({ screenToFlowPosition: (position: { x: number; y: number }) => position }),
    ReactFlow: ({ nodes, onNodeClick }: any) => <div data-testid="react-flow">{nodes.map((node: any) => node.type === "circuitPart"
      ? <button key={node.id} type="button" onClick={event => onNodeClick?.(event, node)}>Select {node.id}</button>
      : null)}</div>,
    Background: pass,
    Controls: pass,
    MiniMap: pass,
    Handle: pass,
    Position: { Left: "left", Right: "right", Top: "top" },
    ConnectionLineType: { SmoothStep: "smoothstep" },
    addEdge: (edge: any, edges: any[]) => [...edges, edge],
    applyEdgeChanges: (_changes: any[], edges: any[]) => edges,
    applyNodeChanges: (_changes: any[], nodes: any[]) => nodes,
  };
});

vi.mock("../renderer/src/panels/cad/CadViewport", () => ({ CadViewport: () => <div data-testid="cad-viewport" /> }));

afterEach(cleanup);

describe("native select controls", () => {
  const alphaModel = JSON.stringify({ ...emptyCadModel(), parts: [{ ...createCadPart("box", []), id: "box-alpha", name: "Alpha body" }] });
  const betaModel = JSON.stringify({ ...emptyCadModel(), parts: [{ ...createCadPart("box", []), id: "box-beta", name: "Beta body" }] });
  const list = vi.fn(async () => [
    { name: "alpha.json", relativePath: "alpha.json", kind: "file" as const },
    { name: "beta.json", relativePath: "beta.json", kind: "file" as const },
  ]);
  const readText = vi.fn(async (path: string) => path === "cad/beta.json" ? betaModel : alphaModel);

  beforeEach(() => {
    vi.clearAllMocks();
    Object.defineProperty(window, "crimson", {
      configurable: true,
      value: { projectFiles: { list, readText, writeText: vi.fn() }, saveCircuit: vi.fn() },
    });
  });

  it("keeps all four controls native and verifies their change handlers in the renderer", async () => {
    const onSettingsChange = vi.fn();
    const runEngine = vi.fn(async () => ({ ok: true }));
    const { container } = render(<>
      <SettingsDialog settings={DEFAULT_SETTINGS} onChange={onSettingsChange} onClose={vi.fn()} onResetLayout={vi.fn()} />
      <PhysicsPanel runEngine={runEngine} registerRun={vi.fn()} />
      <CircuitPanel runEngine={runEngine} registerRun={vi.fn()} />
      <CadModelerPanel projectPath="/projects/demo" />
    </>);

    await screen.findByDisplayValue("Alpha body");
    expect(container.querySelectorAll("select")).toHaveLength(3);

    fireEvent.change(screen.getByRole("combobox", { name: "Appearance theme" }), { target: { value: "light" } });
    expect(onSettingsChange).toHaveBeenCalledWith({ ...DEFAULT_SETTINGS, theme: "light" });

    fireEvent.change(screen.getByRole("combobox", { name: "Simulation model" }), { target: { value: "mechanics" } });
    expect(screen.getByText("Editable mechanics scene")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Run simulation" }));
    await waitFor(() => expect(runEngine.mock.calls.some(([request]: any[]) => request.tool === "mechanics")).toBe(true));

    fireEvent.click(screen.getByRole("button", { name: "Select V1" }));
    expect(container.querySelectorAll("select")).toHaveLength(4);
    fireEvent.change(screen.getByRole("combobox", { name: "Source waveform" }), { target: { value: "dc" } });
    fireEvent.click(screen.getByRole("button", { name: "Run ngspice" }));
    await waitFor(() => expect(runEngine.mock.calls.some(([request]: any[]) => request.tool === "circuit")).toBe(true));
    const circuitRequest = runEngine.mock.calls.find(([request]: any[]) => request.tool === "circuit")?.[0] as any;
    expect(circuitRequest.params.components.find((part: any) => part.ref === "V1").sourceMode).toBe("dc");

    fireEvent.change(screen.getByRole("combobox", { name: "Open saved CAD model" }), { target: { value: "beta" } });
    await screen.findByDisplayValue("Beta body");
    expect(readText).toHaveBeenCalledWith("cad/beta.json");
    expect(screen.getByText("Opened beta.json.")).toBeTruthy();
    expect(container.querySelectorAll("select")).toHaveLength(4);
  });
});
