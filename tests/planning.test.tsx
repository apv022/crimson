import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { PlanningPanel } from "../renderer/src/panels/PlanningPanel";
import { validateDesign } from "../renderer/src/panels/planning/model";

const sample = {
  name: "sample",
  boxes: [{ id: 1, x: 40, y: 55, note: "Original note" }],
  links: [],
};

let list: ReturnType<typeof vi.fn>;
let readText: ReturnType<typeof vi.fn>;
let writeText: ReturnType<typeof vi.fn>;

beforeEach(() => {
  list = vi.fn().mockResolvedValue([{ name: "sample.json", relativePath: "wireframe/sample.json", kind: "file" }]);
  readText = vi.fn().mockResolvedValue(JSON.stringify(sample));
  writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(window, "crimson", {
    configurable: true,
    value: { projectFiles: { list, readText, writeText } },
  });
});

afterEach(() => cleanup());

describe("Planning design validation", () => {
  it("keeps the exact schema and drops unknown fields", () => {
    const result = validateDesign({
      name: "map_1",
      ignored: true,
      boxes: [{ id: 7, x: 0, y: 4000, note: "note", extra: "discard" }],
      links: [],
    }, "map_1.json");

    expect(result.errors).toEqual([]);
    expect(result.design).toEqual({
      name: "map_1",
      boxes: [{ id: 7, x: 0, y: 4000, note: "note" }],
      links: [],
    });
  });

  it("rejects out-of-range coordinates, duplicate IDs, long notes, and invalid links", () => {
    const result = validateDesign({
      name: "map",
      boxes: [
        { id: 1, x: 4001, y: 0, note: "" },
        { id: 1, x: 0, y: 0, note: "" },
        { id: 3, x: 0, y: 0, note: "x".repeat(2001) },
      ],
      links: [{ from: 1, to: 8 }],
    }, "map.json");

    expect(result.design).toBeUndefined();
    expect(result.errors).toContain("box 1: x must be an integer from 0 to 4000");
    expect(result.errors).toContain("duplicate box id 1");
    expect(result.errors).toContain("box 3: note must be text, max 2000 characters");
    expect(result.errors).toContain("link 0: from and to must be ids of existing boxes");
  });
});

describe("Planning Canvas", () => {
  it("opens a project design, edits a note, and saves it to the project wireframe folder", async () => {
    render(<PlanningPanel />);
    const note = await screen.findByLabelText("Note for box 1") as HTMLTextAreaElement;
    fireEvent.change(note, { target: { value: "Edited note" } });
    fireEvent.click(screen.getByRole("button", { name: /Save/ }));

    await waitFor(() => expect(writeText).toHaveBeenCalledTimes(1));
    expect(writeText).toHaveBeenCalledWith("wireframe/sample.json", expect.any(String));
    expect(JSON.parse(writeText.mock.calls[0][1])).toEqual({
      name: "sample",
      boxes: [{ id: 1, x: 40, y: 55, note: "Edited note" }],
      links: [],
    });
    expect(list).toHaveBeenCalledWith("wireframe");
    expect(readText).toHaveBeenCalledWith("wireframe/sample.json");
  });

  it("opens a project-saved crimson-overview rather than its bundled fallback", async () => {
    list.mockResolvedValue([{ name: "crimson-overview.json", relativePath: "wireframe/crimson-overview.json", kind: "file" }]);
    readText.mockResolvedValue(JSON.stringify({
      name: "crimson-overview",
      boxes: [{ id: 1, x: 20, y: 20, note: "Project-specific overview" }],
      links: [],
    }));
    render(<PlanningPanel />);
    const note = await screen.findByLabelText("Note for box 1") as HTMLTextAreaElement;
    expect(note.value).toBe("Project-specific overview");
    fireEvent.click(screen.getByRole("button", { name: "crimson-overview" }));
    await waitFor(() => expect((screen.getByLabelText("Note for box 1") as HTMLTextAreaElement).value).toBe("Project-specific overview"));
  });

  it("adds a box on double-click and deletes the selected box with Delete", async () => {
    list.mockResolvedValue([]);
    const view = render(<PlanningPanel />);
    await screen.findByText(/Bundled overview/);
    fireEvent.click(screen.getByRole("button", { name: "New" }));
    const canvas = screen.getByLabelText("Planning canvas");
    fireEvent.doubleClick(canvas, { clientX: 300, clientY: 250 });

    expect(view.container.querySelector(".pill")?.textContent).toBe("1 nodes · 0 flows");
    fireEvent.keyDown(window, { key: "Delete" });
    await waitFor(() => expect(view.container.querySelector(".pill")?.textContent).toBe("0 nodes · 0 flows"));
  });

  it("creates an SVG Bézier connection by dragging a port onto another box", async () => {
    readText.mockResolvedValue(JSON.stringify({
      name: "sample",
      boxes: [
        { id: 1, x: 40, y: 55, note: "Source" },
        { id: 2, x: 340, y: 55, note: "Target" },
      ],
      links: [],
    }));
    const view = render(<PlanningPanel />);
    const source = await screen.findByLabelText("Connect from box 1 right port");
    const target = screen.getByLabelText("Note for box 2").closest("[data-box-id]");
    Object.defineProperty(document, "elementFromPoint", { configurable: true, value: vi.fn(() => target) });

    fireEvent.pointerDown(source, { clientX: 220, clientY: 121 });
    fireEvent.pointerMove(window, { clientX: 340, clientY: 121 });
    fireEvent.pointerUp(window, { clientX: 340, clientY: 121 });

    await waitFor(() => expect(view.container.querySelectorAll('svg[aria-label="Design connections"] > path')).toHaveLength(1));
    expect(view.container.querySelector('svg[aria-label="Design connections"] > path')?.getAttribute("d")).toContain("C");
  });
});
