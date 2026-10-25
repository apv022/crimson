/** @vitest-environment jsdom */
import { readFileSync } from "node:fs";
import { fileURLToPath, URL as NodeURL } from "node:url";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import editorStyles from "./editor/CodeMirrorScroll.module.css";
import { ScriptPanel } from "./ScriptPanel";
import { TextEditorPanel } from "./TextEditorPanel";

vi.mock("@uiw/react-codemirror", () => ({
  default: ({
    value,
    onChange,
    className,
    "aria-label": ariaLabel,
  }: {
    value: string;
    onChange: (value: string) => void;
    className?: string;
    "aria-label"?: string;
  }) => <div className={`cm-editor ${className ?? ""}`} data-testid="code-mirror">
    <div className="cm-scroller" data-testid="editor-scroller">
      <textarea aria-label={ariaLabel ?? "Editor contents"} value={value} onChange={event => onChange(event.currentTarget.value)} />
    </div>
  </div>,
}));

afterEach(() => {
  cleanup();
  Reflect.deleteProperty(window, "crimson");
});

describe("CodeMirror panels", () => {
  it("binds each scroller to constrained, visible two-axis scrollbar styling", () => {
    render(<>
      <ScriptPanel log={() => {}} />
      <TextEditorPanel />
    </>);

    const scrollers = screen.getAllByTestId("editor-scroller");
    expect(scrollers).toHaveLength(2);
    for (const scroller of scrollers) {
      expect(scroller.parentElement?.classList.contains("cm-editor")).toBe(true);
      expect(scroller.parentElement?.classList.contains(editorStyles.editor)).toBe(true);
    }

    // JSDOM does not perform layout; verify the scoped rules that constrain the
    // rendered scroller and keep its native scrollbars legible across themes.
    const css = readFileSync(fileURLToPath(new NodeURL("./editor/CodeMirrorScroll.module.css", import.meta.url)), "utf8");
    expect(css).toMatch(/\.editor\s*\{[^}]*height:\s*100%/s);
    expect(css).toMatch(/\.cm-scroller\)[^{]*\{[^}]*height:\s*100%/s);
    expect(css).toMatch(/\.cm-scroller\)[^{]*\{[^}]*overflow:\s*auto/);
    expect(css).toMatch(/scrollbar-gutter:\s*stable/);
    expect(css).toMatch(/scrollbar-color:[^;]*var\(--muted\)/);
    expect(css).toMatch(/\.cm-content\)[^{]*\{[^}]*min-width:\s*max-content/);
    expect(css).toMatch(/\.cm-editor\)[^{]*\{[^}]*color:\s*var\(--text\)/);
    expect(css).toMatch(/\.cm-editor\)[^{]*\{[^}]*background:\s*var\(--editor-bg\)/);
  });

  it("keeps text-editor saving available after edits", async () => {
    const user = userEvent.setup();
    const onSave = vi.fn().mockResolvedValue(undefined);
    render(<TextEditorPanel filePath="notes/readme.txt" initialCode="before" onSave={onSave} />);

    await user.clear(screen.getByRole("textbox", { name: "Text editor contents" }));
    await user.type(screen.getByRole("textbox", { name: "Text editor contents" }), "after");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(onSave).toHaveBeenCalledWith("notes/readme.txt", "after"));
    expect(screen.getByRole("status").textContent).toContain("Saved readme.txt.");
  });

  it("keeps Python save and execution behavior available", async () => {
    const user = userEvent.setup();
    const onSave = vi.fn().mockResolvedValue(undefined);
    const log = vi.fn();
    const runPython = vi.fn().mockResolvedValue({ stdout: "12" });
    Object.defineProperty(window, "crimson", {
      configurable: true,
      value: { runPython },
    });

    render(<ScriptPanel log={log} filePath="scripts/demo.py" initialCode="print(12)" onSave={onSave} />);
    await user.clear(screen.getByRole("textbox", { name: "Editor contents" }));
    await user.type(screen.getByRole("textbox", { name: "Editor contents" }), "print(13)");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(onSave).toHaveBeenCalledWith("scripts/demo.py", "print(13)"));

    await user.click(screen.getByRole("button", { name: "Run script" }));
    await waitFor(() => expect(runPython).toHaveBeenCalledWith("print(13)"));
    expect(screen.getByLabelText("Execution output").textContent).toContain("12");
    expect(log).toHaveBeenCalledWith("12");
  });
});
