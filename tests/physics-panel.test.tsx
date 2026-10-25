/** @vitest-environment jsdom */
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { PhysicsPanel } from "../renderer/src/panels/PhysicsPanel";
import { buildPlotData } from "../renderer/src/panels/plotData";

afterEach(cleanup);

describe("PhysicsPanel scene editor", () => {
  it("labels physics time-series with seconds in Plot / Signal", () => {
    for (const tool_id of ["physics2d", "mechanics"]) {
      const plot = buildPlotData({
        tool_id,
        signals: [{ label: "x position", unit: "m", time: [0, 1], values: [0, 2] }],
      } as CrimsonRun);
      expect((plot.option.xAxis as { name: string }).name).toBe("Time (s)");
    }
  });

  it("adds, selects, and drags a body, then sends the dragged position to the solver", async () => {
    Object.defineProperty(window, "PointerEvent", { value: MouseEvent, configurable: true });
    const runEngine = vi.fn(async () => {});
    render(<PhysicsPanel runEngine={runEngine} registerRun={vi.fn()} />);

    fireEvent.change(screen.getByRole("combobox", { name: "Simulation model" }), { target: { value: "mechanics" } });
    fireEvent.click(screen.getByRole("button", { name: "Add body" }));
    expect(screen.getByRole("button", { name: "Body 2" }).getAttribute("aria-pressed")).toBe("true");

    fireEvent.click(screen.getByRole("button", { name: "Body 1" }));
    expect(screen.getByText("BODY 1 · INITIAL STATE")).toBeTruthy();

    const scene = screen.getByRole("application", { name: "Planar mechanics scene" });
    const body = screen.getByTestId("physics-body-body-2");
    fireEvent.pointerDown(body, { pointerId: 1, clientX: 396, clientY: 170 });
    fireEvent.pointerMove(scene, { pointerId: 1, clientX: 416, clientY: 140 });
    fireEvent.pointerUp(scene, { pointerId: 1, clientX: 416, clientY: 140 });

    expect(screen.getByText("BODY 2 · INITIAL STATE")).toBeTruthy();
    expect((screen.getByRole("spinbutton", { name: /Initial x/ }) as HTMLInputElement).value).toBe("2.625");
    expect((screen.getByRole("spinbutton", { name: /Initial y/ }) as HTMLInputElement).value).toBe("0.9375");

    const rotationHandle = screen.getByTestId("physics-rotation-handle-body-2");
    fireEvent.pointerDown(rotationHandle, { pointerId: 2, clientX: 446, clientY: 150 });
    fireEvent.pointerMove(scene, { pointerId: 2, clientX: 404, clientY: 108 });
    fireEvent.pointerUp(scene, { pointerId: 2, clientX: 404, clientY: 108 });
    const theta = Number((screen.getByRole("spinbutton", { name: /Orientation θ/ }) as HTMLInputElement).value);
    expect(theta).toBeCloseTo(Math.PI / 2, 10);

    fireEvent.click(screen.getByRole("button", { name: "Run simulation" }));
    await waitFor(() => expect(runEngine).toHaveBeenCalledTimes(1));
    const request = runEngine.mock.calls[0][0] as any;
    expect(request.tool).toBe("mechanics");
    expect(request.params.bodies[1]).toMatchObject({ name: "Body 2", x: 2.625, y: 0.9375, theta: Math.PI / 2 });
  });
});
