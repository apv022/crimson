import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  renderers: [] as Array<Record<string, any>>,
  controls: [] as Array<Record<string, any>>,
}));

vi.mock("three", async importOriginal => {
  const actual = await importOriginal<typeof import("three")>();
  class MockWebGLRenderer {
    domElement = document.createElement("canvas");
    options: unknown;
    setPixelRatio = vi.fn();
    setClearColor = vi.fn();
    setSize = vi.fn();
    render = vi.fn();
    dispose = vi.fn();
    forceContextLoss = vi.fn();

    constructor(options: unknown) {
      this.options = options;
      mocks.renderers.push(this);
    }
  }
  return { ...actual, WebGLRenderer: MockWebGLRenderer };
});

vi.mock("three/examples/jsm/controls/OrbitControls.js", () => ({
  OrbitControls: class MockOrbitControls {
    target = { set: vi.fn() };
    enableDamping = false;
    dampingFactor = 0;
    minDistance = 0;
    maxDistance = 0;
    update = vi.fn();
    addEventListener = vi.fn();
    removeEventListener = vi.fn();
    dispose = vi.fn();

    constructor() {
      mocks.controls.push(this);
    }
  },
}));

import { CadViewport } from "../renderer/src/panels/cad/CadViewport";

class ResizeObserverStub {
  static instances: ResizeObserverStub[] = [];
  private readonly callback: ResizeObserverCallback;
  private target?: Element;
  disconnect = vi.fn();

  constructor(callback: ResizeObserverCallback) {
    this.callback = callback;
    ResizeObserverStub.instances.push(this);
  }

  observe(target: Element) {
    this.target = target;
  }

  trigger() {
    if (!this.target) return;
    this.callback([{ target: this.target } as ResizeObserverEntry], this as unknown as ResizeObserver);
  }
}

describe("CAD viewport WebGL lifecycle", () => {
  let root: Root | undefined;
  let container: HTMLDivElement;
  let originalResizeObserver: typeof ResizeObserver | undefined;
  let originalDevicePixelRatio: number;
  let originalActEnvironment: boolean | undefined;
  let originalRequestAnimationFrame: typeof requestAnimationFrame | undefined;
  let originalCancelAnimationFrame: typeof cancelAnimationFrame | undefined;

  beforeEach(() => {
    originalActEnvironment = (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT;
    (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    mocks.renderers.length = 0;
    mocks.controls.length = 0;
    ResizeObserverStub.instances = [];
    originalResizeObserver = globalThis.ResizeObserver;
    originalRequestAnimationFrame = globalThis.requestAnimationFrame;
    originalCancelAnimationFrame = globalThis.cancelAnimationFrame;
    originalDevicePixelRatio = window.devicePixelRatio;
    Object.defineProperty(window, "devicePixelRatio", { configurable: true, value: 2 });
    globalThis.ResizeObserver = ResizeObserverStub as unknown as typeof ResizeObserver;
    globalThis.requestAnimationFrame = vi.fn(() => 1);
    globalThis.cancelAnimationFrame = vi.fn();
    container = document.createElement("div");
    document.body.appendChild(container);
  });

  afterEach(() => {
    if (root) act(() => root?.unmount());
    root = undefined;
    container.remove();
    if (originalResizeObserver) globalThis.ResizeObserver = originalResizeObserver;
    else delete (globalThis as { ResizeObserver?: typeof ResizeObserver }).ResizeObserver;
    if (originalRequestAnimationFrame) globalThis.requestAnimationFrame = originalRequestAnimationFrame;
    else delete (globalThis as { requestAnimationFrame?: typeof requestAnimationFrame }).requestAnimationFrame;
    if (originalCancelAnimationFrame) globalThis.cancelAnimationFrame = originalCancelAnimationFrame;
    else delete (globalThis as { cancelAnimationFrame?: typeof cancelAnimationFrame }).cancelAnimationFrame;
    Object.defineProperty(window, "devicePixelRatio", { configurable: true, value: originalDevicePixelRatio });
    (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = originalActEnvironment;
    vi.restoreAllMocks();
  });

  it("waits for an active nonzero layout and releases the renderer on unmount", () => {
    act(() => {
      root = createRoot(container);
      root.render(<CadViewport parts={[]} selectedId={null} onSelect={() => {}} />);
    });

    const host = container.querySelector<HTMLElement>("[aria-label='3D CAD viewport']");
    expect(host).not.toBeNull();
    Object.defineProperty(host, "clientWidth", { configurable: true, value: 0 });
    Object.defineProperty(host, "clientHeight", { configurable: true, value: 0 });
    const observer = ResizeObserverStub.instances[0];
    act(() => observer.trigger());
    expect(mocks.renderers).toHaveLength(0);

    Object.defineProperty(host, "clientWidth", { configurable: true, value: 640 });
    Object.defineProperty(host, "clientHeight", { configurable: true, value: 420 });
    act(() => observer.trigger());

    expect(mocks.renderers).toHaveLength(1);
    expect(mocks.renderers[0].options).toMatchObject({ antialias: false, powerPreference: "low-power" });
    expect(mocks.renderers[0].setPixelRatio).toHaveBeenCalledWith(1.5);
    expect(mocks.renderers[0].setSize).toHaveBeenCalledWith(640, 420, false);

    Object.defineProperty(host, "clientWidth", { configurable: true, value: 0 });
    Object.defineProperty(host, "clientHeight", { configurable: true, value: 0 });
    act(() => observer.trigger());
    Object.defineProperty(host, "clientWidth", { configurable: true, value: 640 });
    Object.defineProperty(host, "clientHeight", { configurable: true, value: 420 });
    act(() => observer.trigger());
    expect(mocks.renderers[0].setSize).toHaveBeenCalledTimes(2);

    act(() => root?.unmount());
    root = undefined;
    expect(mocks.controls[0].dispose).toHaveBeenCalledOnce();
    expect(mocks.renderers[0].dispose).toHaveBeenCalledOnce();
    expect(mocks.renderers[0].forceContextLoss).toHaveBeenCalledOnce();
  });
});
