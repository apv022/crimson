import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { DEFAULT_LAYOUT, loadLayout } from "../renderer/src/app/layout";
import { TOOLS } from "../renderer/src/app/tools";
import { ProjectPanel } from "../renderer/src/components/ProjectPanel";

describe("live tool routes and saved layout migration", () => {
  beforeEach(() => localStorage.clear());

  it("routes the editor and CAD modeler without exposing retired tools", () => {
    const ids = TOOLS.map(tool => tool.id);
    expect(ids).toContain("editor");
    expect(ids).toContain("cad");
    expect(ids).not.toContain("experiment");
    expect(ids).not.toContain("plots");
  });

  it("migrates retired tabs in place while retaining saved layout structure", () => {
    const saved = JSON.parse(JSON.stringify(DEFAULT_LAYOUT)) as any;
    const workspace = saved.layout.children[1].children[0].children[0];
    workspace.weight = 63;
    workspace.children = workspace.children.filter((tab: any) => !["editor", "cad"].includes(tab.component));
    workspace.children.push(
      { type: "tab", id: "tool-experiment", name: "Experiment Lab", component: "experiment" },
      { type: "tab", id: "tool-plots", name: "Plot / Signal Viewer", component: "plots" },
      { type: "tab", id: "custom-panel", name: "My panel", component: "custom" },
    );
    localStorage.setItem("crimson.layout.v2", JSON.stringify(saved));

    const model = loadLayout();
    expect(model.getNodeById("tool-experiment")).toBeUndefined();
    expect(model.getNodeById("tool-plots")).toBeUndefined();
    expect(model.getNodeById("tool-editor")).toBeDefined();
    expect(model.getNodeById("tool-cad")).toBeDefined();
    expect(model.getNodeById("custom-panel")).toBeDefined();
    expect(model.getNodeById("workspace-tabs")?.getWeight()).toBe(63);

    const migrated = JSON.parse(localStorage.getItem("crimson.layout.v2")!);
    expect(migrated.layout.children[1].children[0].children[0].weight).toBe(63);
    expect(migrated.layout.children[1].children[0].children[0].children.some((tab: any) => tab.component === "custom")).toBe(true);
  });

  it("opens Python and text files in their editors and routes CAD files to the modeler", async () => {
    const entries = [
      { name: "script.py", relativePath: "script.py", kind: "file" as const },
      { name: "notes.md", relativePath: "notes.md", kind: "file" as const },
      { name: "part.stl", relativePath: "part.stl", kind: "file" as const },
    ];
    Object.defineProperty(window, "crimson", {
      configurable: true,
      value: { projectFiles: { list: vi.fn().mockResolvedValue(entries) } },
    });
    const onOpenFile = vi.fn();
    const selectTool = vi.fn();
    render(<ProjectPanel
      projectPath="/project"
      selectTool={selectTool}
      onOpenProject={vi.fn()}
      selectedFilePath={null}
      onSelectFile={vi.fn()}
      onOpenFile={onOpenFile}
    />);

    await waitFor(() => expect(screen.getByRole("button", { name: /script\.py/ })).toBeTruthy());
    fireEvent.doubleClick(screen.getByRole("button", { name: /script\.py/ }));
    fireEvent.doubleClick(screen.getByRole("button", { name: /notes\.md/ }));
    fireEvent.doubleClick(screen.getByRole("button", { name: /part\.stl/ }));

    expect(onOpenFile.mock.calls).toEqual([["script.py"], ["notes.md"]]);
    expect(selectTool).toHaveBeenCalledWith("cad");
  });
});
