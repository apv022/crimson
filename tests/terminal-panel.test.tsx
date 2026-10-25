/** @vitest-environment jsdom */
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { TerminalPanel } from "../renderer/src/components/TerminalPanel";

const xtermMocks = vi.hoisted(() => ({ instances: [] as any[] }));

vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    cols = 80;
    rows = 24;
    container?: HTMLElement;
    openWidth = 0;
    openHeight = 0;
    dataListener?: (data: string) => void;
    resizeListener?: (size: { cols: number; rows: number }) => void;
    fitAddon?: { fit: () => void };
    write = vi.fn((_data: string, callback?: () => void) => callback?.());
    open = vi.fn((container: HTMLElement) => {
      this.container = container;
      this.openWidth = container.clientWidth;
      this.openHeight = container.clientHeight;
    });
    loadAddon = vi.fn((addon: { fit: () => void }) => { this.fitAddon = addon; });
    onData = vi.fn((callback: (data: string) => void) => {
      this.dataListener = callback;
      return { dispose: vi.fn() };
    });
    onResize = vi.fn((callback: (size: { cols: number; rows: number }) => void) => {
      this.resizeListener = callback;
      return { dispose: vi.fn() };
    });
    focus = vi.fn();
    dispose = vi.fn();

    constructor() { xtermMocks.instances.push(this); }
  },
}));

vi.mock("@xterm/addon-fit", () => ({
  FitAddon: class {
    fit = vi.fn(() => {
      const terminal = xtermMocks.instances.at(-1);
      terminal.cols = 132;
      terminal.rows = 38;
      terminal.resizeListener?.({ cols: terminal.cols, rows: terminal.rows });
    });
  },
}));

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = false;
});

describe("TerminalPanel", () => {
  let resize: ResizeObserverCallback | undefined;
  let width: number;
  let height: number;
  let bridge: {
    getProject: ReturnType<typeof vi.fn>;
    terminal: {
      start: ReturnType<typeof vi.fn>;
      write: ReturnType<typeof vi.fn>;
      resize: ReturnType<typeof vi.fn>;
      stop: ReturnType<typeof vi.fn>;
      onOutput: ReturnType<typeof vi.fn>;
      onExit: ReturnType<typeof vi.fn>;
    };
  };

  beforeEach(() => {
    (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    xtermMocks.instances.length = 0;
    resize = undefined;
    width = 0;
    height = 0;
    vi.stubGlobal("ResizeObserver", class {
      constructor(callback: ResizeObserverCallback) { resize = callback; }
      observe = vi.fn();
      disconnect = vi.fn();
      unobserve = vi.fn();
    });
    vi.stubGlobal("requestAnimationFrame", (callback: FrameRequestCallback) => {
      callback(0);
      return 1;
    });
    vi.stubGlobal("cancelAnimationFrame", vi.fn());

    const outputListeners: Array<(data: string) => void> = [];
    bridge = {
      getProject: vi.fn(async () => "/work/projects/demo"),
      terminal: {
        start: vi.fn(async () => ({ running: true, cwd: "/work/projects/demo" })),
        write: vi.fn(async () => true),
        resize: vi.fn(async () => true),
        stop: vi.fn(async () => true),
        onOutput: vi.fn((callback: (data: string) => void) => {
          outputListeners.push(callback);
          return () => {};
        }),
        onExit: vi.fn(() => () => {}),
      },
    };
    Object.defineProperty(window, "crimson", { configurable: true, value: bridge });
    (bridge as any).emitOutput = (data: string) => outputListeners.forEach(callback => callback(data));
  });

  it("starts lazily when the hidden Terminal tab becomes visible and forwards input/output", async () => {
    const view = render(<TerminalPanel />);
    const container = view.container.querySelector(".terminal-emulator") as HTMLElement;
    Object.defineProperties(container, {
      clientWidth: { configurable: true, get: () => width },
      clientHeight: { configurable: true, get: () => height },
    });

    expect(bridge.terminal.start).not.toHaveBeenCalled();
    expect(xtermMocks.instances[0].open).not.toHaveBeenCalled();

    // Selecting the tab makes FlexLayout's previously display:none content measurable.
    act(() => {
      width = 960;
      height = 420;
      resize?.([], {} as ResizeObserver);
    });
    await waitFor(() => expect(screen.getByText("RUNNING")).toBeTruthy());
    expect(bridge.getProject).toHaveBeenCalledOnce();
    expect(bridge.terminal.start).toHaveBeenCalledWith({ cols: 132, rows: 38 });
    expect(screen.getByText("/work/projects/demo")).toBeTruthy();

    const terminal = xtermMocks.instances[0];
    expect(terminal.open).toHaveBeenCalledOnce();
    expect(terminal.openWidth).toBe(960);
    expect(terminal.openHeight).toBe(420);
    expect(terminal.fitAddon.fit).toHaveBeenCalledOnce();
    terminal.dataListener("ls\r");
    await waitFor(() => expect(bridge.terminal.write).toHaveBeenCalledWith("ls\r"));

    (bridge as any).emitOutput("file-a\n");
    await waitFor(() => expect(terminal.write).toHaveBeenCalledWith("file-a\n", expect.any(Function)));
  });

  it("shows a clear ERROR when the PTY cannot start", async () => {
    bridge.terminal.start.mockRejectedValueOnce(new Error("PTY unavailable"));
    const view = render(<TerminalPanel />);
    const container = view.container.querySelector(".terminal-emulator") as HTMLElement;
    Object.defineProperties(container, {
      clientWidth: { configurable: true, get: () => width },
      clientHeight: { configurable: true, get: () => height },
    });

    act(() => {
      width = 800;
      height = 300;
      resize?.([], {} as ResizeObserver);
    });
    await waitFor(() => expect(screen.getByText("ERROR")).toBeTruthy());
    expect(screen.getByText("PTY unavailable")).toBeTruthy();
  });
});
