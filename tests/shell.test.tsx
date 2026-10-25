import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { readFileSync } from "node:fs";
import { mkdtemp, mkdir, readFile, rm, symlink, writeFile } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { createRequire } from "node:module";
import { createProjectFilesService } from "../electron/services/project-files.cjs";
import { loadLayout, DEFAULT_LAYOUT } from "../renderer/src/app/layout";
import { TOOLS } from "../renderer/src/app/tools";
import { loadSettings } from "../renderer/src/app/settings";
import { ProjectPanel } from "../renderer/src/components/ProjectPanel";
import { SettingsDialog } from "../renderer/src/components/SettingsDialog";

const require = createRequire(import.meta.url);
const { registerIpcHandlers } = require("../electron/register-ipc.cjs");

let temporaryRoot = "";

afterEach(async () => {
  if (temporaryRoot) await rm(temporaryRoot, { recursive: true, force: true });
  temporaryRoot = "";
  localStorage.clear();
});

describe("project file service", () => {
  it("lists, reads, and writes files within the selected project", async () => {
    temporaryRoot = await mkdtemp(path.join(os.tmpdir(), "crimson-project-files-"));
    await mkdir(path.join(temporaryRoot, "scripts"));
    await writeFile(path.join(temporaryRoot, "scripts", "demo.py"), "print('before')\n");
    const service = createProjectFilesService({ getProjectRoot: () => temporaryRoot });

    await expect(service.list()).resolves.toEqual([{ name: "scripts", relativePath: "scripts", kind: "directory" }]);
    await expect(service.list("scripts")).resolves.toEqual([{ name: "demo.py", relativePath: "scripts/demo.py", kind: "file" }]);
    await expect(service.readText("scripts/demo.py")).resolves.toBe("print('before')\n");
    await service.writeText("scripts/demo.py", "print('saved')\n");
    await expect(readFile(path.join(temporaryRoot, "scripts", "demo.py"), "utf8")).resolves.toBe("print('saved')\n");
  });

  it("rejects traversal, absolute paths, symlink escapes, binary data, and oversized reads", async () => {
    temporaryRoot = await mkdtemp(path.join(os.tmpdir(), "crimson-project-files-"));
    const outside = await mkdtemp(path.join(os.tmpdir(), "crimson-project-outside-"));
    await writeFile(path.join(outside, "secret.txt"), "private");
    await symlink(outside, path.join(temporaryRoot, "escape"));
    await writeFile(path.join(temporaryRoot, "binary.bin"), Buffer.from([0xff, 0xfe]));
    await writeFile(path.join(temporaryRoot, "large.txt"), Buffer.alloc(2 * 1024 * 1024 + 1, 65));
    const service = createProjectFilesService({ getProjectRoot: () => temporaryRoot });

    await expect(service.readText("../secret.txt")).rejects.toThrow();
    await expect(service.readText(path.join(outside, "secret.txt"))).rejects.toThrow();
    await expect(service.readText("escape/secret.txt")).rejects.toThrow(/symbolic/i);
    await expect(service.readText("binary.bin")).rejects.toThrow(/UTF-8/i);
    await expect(service.readText("large.txt")).rejects.toThrow(/read limit/i);
    await rm(outside, { recursive: true, force: true });
  });

  it("registers the project-file IPC methods without removing terminal IPC", async () => {
    temporaryRoot = await mkdtemp(path.join(os.tmpdir(), "crimson-project-files-"));
    const handlers = new Map<string, (...args: any[]) => any>();
    registerIpcHandlers({
      ipcMain: { handle: (channel: string, handler: (...args: any[]) => any) => handlers.set(channel, handler) },
      dialog: {}, getMainWindow: () => undefined, getProjectRoot: () => temporaryRoot,
      setProjectRoot: () => undefined, ensureProjectFolders: async () => undefined,
      runService: {}, pythonKernel: {}, terminalService: { start() {}, write() {}, resize() {}, stop() {}, restart() {} },
    });
    expect(handlers.has("crimson:terminal-start")).toBe(true);
    expect(handlers.has("crimson:terminal-input")).toBe(true);
    expect(handlers.has("crimson:project-files-list")).toBe(true);
    expect(await handlers.get("crimson:project-files-list")!({}, undefined)).toEqual([]);
  });
});

describe("project explorer", () => {
  const list = vi.fn();
  const readText = vi.fn();
  const writeText = vi.fn();
  const selectTool = vi.fn();
  const onSelectFile = vi.fn();
  const onOpenFile = vi.fn();
  const onOpenProject = vi.fn();

  beforeEach(() => {
    vi.clearAllMocks();
    list.mockImplementation(async (directory?: string) => directory === "scripts"
      ? [{ name: "model.py", relativePath: "scripts/model.py", kind: "file" }]
      : [
        { name: "scripts", relativePath: "scripts", kind: "directory" },
        { name: "README.md", relativePath: "README.md", kind: "file" },
      ]);
    Object.defineProperty(window, "crimson", { configurable: true, value: { projectFiles: { list, readText, writeText } } });
  });

  it("expands directories, marks selected files, opens Python files on double-click, and filters", async () => {
    render(<ProjectPanel projectPath="/projects/demo" selectTool={selectTool} onOpenProject={onOpenProject} selectedFilePath="scripts/model.py" onSelectFile={onSelectFile} onOpenFile={onOpenFile} />);
    const scriptsFolder = await screen.findByRole("button", { name: /scripts/i });
    fireEvent.click(scriptsFolder);
    const pythonFile = await screen.findByRole("button", { name: /model.py/i });
    expect(pythonFile.getAttribute("aria-current")).toBe("true");
    fireEvent.click(pythonFile);
    expect(onSelectFile).toHaveBeenCalledWith("scripts/model.py");
    fireEvent.doubleClick(pythonFile);
    expect(onOpenFile).toHaveBeenCalledWith("scripts/model.py");

    fireEvent.change(screen.getByRole("textbox", { name: "Filter project files" }), { target: { value: "readme" } });
    await waitFor(() => expect(list).toHaveBeenCalledWith("scripts"));
    expect(await screen.findByRole("button", { name: /README.md/i })).toBeTruthy();
  });
});

describe("settings and live tool navigation", () => {
  it("applies appearance changes and validates persisted settings", () => {
    const onChange = vi.fn();
    render(<SettingsDialog settings={{ theme: "dark", accent: "#c8102e", fontSize: 13 }} onChange={onChange} onClose={vi.fn()} onResetLayout={vi.fn()} />);
    fireEvent.change(screen.getByRole("combobox", { name: "Appearance theme" }), { target: { value: "light" } });
    expect(onChange).toHaveBeenCalledWith({ theme: "light", accent: "#c8102e", fontSize: 13 });
    localStorage.setItem("crimson.settings", JSON.stringify({ theme: "light", accent: "invalid", fontSize: 99 }));
    expect(loadSettings()).toEqual({ theme: "light", accent: "#c8102e", fontSize: 16 });
  });

  it("does not register or retain the removed Plot / Signal Viewer tool", () => {
    expect(TOOLS.some(tool => tool.id === "plots")).toBe(false);
    expect(JSON.stringify(DEFAULT_LAYOUT)).not.toContain('"plots"');

    const oldLayout = JSON.parse(JSON.stringify(DEFAULT_LAYOUT));
    const workspace = oldLayout.layout.children[1].children[0].children[0];
    workspace.children.push({ type: "tab", id: "tool-plots", name: "Plot / Signal", component: "plots" });
    localStorage.setItem("crimson.layout.v2", JSON.stringify(oldLayout));
    expect(loadLayout().getNodeById("tool-plots")).toBeUndefined();
  });

  it("keeps CodeMirror autocomplete popups readable with active theme colors", () => {
    const css = readFileSync(path.resolve(process.cwd(), "renderer/src/styles.css"), "utf8");
    expect(css).toMatch(/\.cm-tooltip\s*\{[^}]*color:\s*var\(--text\)[^}]*background:\s*var\(--surface-2\)/);
    expect(css).toMatch(/\.cm-tooltip-autocomplete ul li\[aria-selected\]\s*\{[^}]*background:\s*var\(--accent-soft\)/);
  });
});
