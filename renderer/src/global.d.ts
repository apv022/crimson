export {};

declare global {
  type CrimsonSignal = { label: string; unit: string; time: number[]; values: number[] };
  type CrimsonRun = {
    ok: boolean;
    tool_id?: string;
    title?: string;
    run_id?: string;
    metadata?: Record<string, unknown>;
    signals?: CrimsonSignal[];
    error?: string;
  };
  type CrimsonRequest = { tool: string; params: Record<string, unknown> };

  interface Window {
    crimson: {
      reportError: (report: { name?: string; message?: string; stack?: string } | string) => void;
      run: (request: CrimsonRequest) => Promise<CrimsonRun>;
      saveCircuit: (circuit: Record<string, unknown>) => Promise<string | null>;
      runPython: (code: string) => Promise<{ stdout: string; error?: string }>;
      getProject: () => Promise<string>;
      toggleFullscreen: () => Promise<boolean>;
      chooseProject: () => Promise<string | null>;
      projectFiles: {
        list: (relativeDirectory?: string) => Promise<Array<{ name: string; relativePath: string; kind: "file" | "directory" }>>;
        readText: (relativePath: string) => Promise<string>;
        writeText: (relativePath: string, contents: string) => Promise<void>;
      };
      terminal: {
        start: (dimensions: { cols: number; rows: number }) => Promise<{ running: boolean; cwd: string }>;
        write: (data: string) => Promise<boolean>;
        resize: (dimensions: { cols: number; rows: number }) => Promise<boolean>;
        stop: () => Promise<boolean>;
        onOutput: (callback: (data: string) => void) => () => void;
        onExit: (callback: (details: { exitCode: number | null; signal: number | null }) => void) => () => void;
      };
      onFullscreenChange: (callback: (fullscreen: boolean) => void) => () => void;
    };
  }
}
