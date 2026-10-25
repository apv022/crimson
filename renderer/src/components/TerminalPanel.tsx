import { useEffect, useRef, useState } from "react";
import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import styles from "./TerminalPanel.module.css";

type TerminalStatus = "idle" | "starting" | "running" | "stopped" | "error";
const MAX_OUTPUT_CHUNK = 64 * 1024;

export function TerminalPanel() {
  const containerRef = useRef<HTMLDivElement>(null);
  const terminalRef = useRef<Terminal>();
  const runningRef = useRef(false);
  const [status, setStatus] = useState<TerminalStatus>("idle");
  const [statusMessage, setStatusMessage] = useState("");

  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;

    const terminal = new Terminal({
      cursorBlink: true,
      convertEol: false,
      fontFamily: "'DM Mono', monospace",
      fontSize: 11,
      theme: {
        background: "#171a21",
        foreground: "#d9dee8",
        cursor: "#c8102e",
        selectionBackground: "#454b58",
      },
    });
    const fitAddon = new FitAddon();
    terminal.loadAddon(fitAddon);
    terminalRef.current = terminal;
    let disposed = false;
    let terminalOpened = false;
    let outputQueue: string[] = [];
    let outputHead = 0;
    let outputOffset = 0;
    let outputWritePending = false;
    let outputTimer: ReturnType<typeof setTimeout> | undefined;
    let fitFrame = 0;
    let lastFitWidth = -1;
    let lastFitHeight = -1;

    const scheduleOutputWrite = () => {
      if (disposed || outputWritePending || outputHead >= outputQueue.length || outputTimer !== undefined) return;
      outputTimer = setTimeout(() => {
        outputTimer = undefined;
        if (disposed || outputHead >= outputQueue.length) return;

        let remaining = MAX_OUTPUT_CHUNK;
        const chunks: string[] = [];
        while (remaining > 0 && outputHead < outputQueue.length) {
          const head = outputQueue[outputHead];
          let count = Math.min(remaining, head.length - outputOffset);
          if (outputOffset + count < head.length && count > 0) {
            const lastCode = head.charCodeAt(outputOffset + count - 1);
            const nextCode = head.charCodeAt(outputOffset + count);
            if (lastCode >= 0xd800 && lastCode <= 0xdbff && nextCode >= 0xdc00 && nextCode <= 0xdfff) count += 1;
          }
          chunks.push(head.slice(outputOffset, outputOffset + count));
          outputOffset += count;
          remaining -= count;
          if (outputOffset === head.length) {
            outputHead += 1;
            outputOffset = 0;
          }
        }
        if (outputHead > 256 && outputHead * 2 > outputQueue.length) {
          outputQueue = outputQueue.slice(outputHead);
          outputHead = 0;
        }

        outputWritePending = true;
        terminal.write(chunks.join(""), () => {
          outputWritePending = false;
          scheduleOutputWrite();
        });
      }, 0);
    };

    const inputSubscription = terminal.onData(data => {
      if (!runningRef.current) return;
      void window.crimson.terminal.write(data).catch(error => {
        if (disposed) return;
        setStatus("error");
        setStatusMessage(error instanceof Error ? error.message : String(error));
      });
    });
    const resizeSubscription = terminal.onResize(({ cols, rows }) => {
      if (!runningRef.current) return;
      void window.crimson.terminal.resize({ cols, rows }).catch(error => {
        if (disposed) return;
        setStatus("error");
        setStatusMessage(error instanceof Error ? error.message : String(error));
      });
    });
    const unsubscribeOutput = window.crimson.terminal.onOutput(data => {
      if (disposed) return;
      outputQueue.push(data);
      scheduleOutputWrite();
    });
    const unsubscribeExit = window.crimson.terminal.onExit(({ exitCode, signal }) => {
      if (disposed) return;
      runningRef.current = false;
      setStatus("stopped");
      setStatusMessage(exitCode === null ? "Shell stopped" : `Shell exited (${exitCode}${signal ? `, signal ${signal}` : ""})`);
    });
    let startAttempted = false;
    const fitIfVisible = () => {
      if (fitFrame || disposed) return;
      fitFrame = requestAnimationFrame(() => {
        fitFrame = 0;
        const width = container.clientWidth;
        const height = container.clientHeight;
        if (disposed || width <= 0 || height <= 0 || (width === lastFitWidth && height === lastFitHeight)) return;
        lastFitWidth = width;
        lastFitHeight = height;
        try {
          if (!terminalOpened) {
            terminal.open(container);
            terminalOpened = true;
          }
          fitAddon.fit();
        } catch (error) {
          setStatus("error");
          setStatusMessage(error instanceof Error ? error.message : String(error));
          return;
        }

        // FlexLayout keeps tab contents mounted but hides inactive tabs with
        // display:none. Start only after selection makes this element measurable
        // and xterm has been fitted to its visible dimensions.
        if (startAttempted) return;
        startAttempted = true;
        runningRef.current = false;
        setStatus("starting");
        setStatusMessage("");
        void (async () => {
          try {
            const projectRoot = await window.crimson.getProject();
            if (!projectRoot?.trim()) throw new Error("No project directory is available for the terminal.");
            if (disposed) return;

            const result = await window.crimson.terminal.start({ cols: terminal.cols, rows: terminal.rows });
            if (!result.running) throw new Error("The terminal process did not start.");
            if (disposed) return;

            runningRef.current = true;
            setStatus("running");
            setStatusMessage(result.cwd || projectRoot);
            terminal.focus();
          } catch (error) {
            if (disposed) return;
            setStatus("error");
            setStatusMessage(error instanceof Error ? error.message : String(error));
          }
        })();
      });
    };
    const observer = new ResizeObserver(fitIfVisible);
    observer.observe(container);

    return () => {
      disposed = true;
      if (outputTimer !== undefined) clearTimeout(outputTimer);
      if (fitFrame) cancelAnimationFrame(fitFrame);
      outputQueue = [];
      outputHead = 0;
      observer.disconnect();
      inputSubscription.dispose();
      resizeSubscription.dispose();
      unsubscribeOutput();
      unsubscribeExit();
      runningRef.current = false;
      void window.crimson.terminal.stop().catch(() => {});
      terminal.dispose();
      terminalRef.current = undefined;
    };
  }, []);

  const statusLabel = status === "running" ? "RUNNING" : status === "starting" ? "STARTING" : status === "error" ? "ERROR" : status === "stopped" ? "STOPPED" : "READY";

  return <div className="terminal-panel">
    <div className="terminal-toolbar">
      <span className={`terminal-status terminal-status-${status}`} />
      <span className="terminal-title">TERMINAL</span>
      <span className="terminal-status-label">{statusLabel}</span>
      {statusMessage && <span className="terminal-status-message" title={statusMessage}>{statusMessage}</span>}
      <span className="terminal-disclaimer">Shell runs with your user permissions · not sandboxed</span>
    </div>
    <div className={`terminal-emulator ${styles.emulator}`} ref={containerRef} onMouseDown={() => terminalRef.current?.focus()} />
  </div>;
}
