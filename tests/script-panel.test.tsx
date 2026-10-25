/** @vitest-environment jsdom */
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ScriptPanel } from "../renderer/src/panels/ScriptPanel";

vi.mock("@uiw/react-codemirror", () => ({
  default: ({ value, onChange }: { value: string; onChange: (value: string) => void }) => (
    <textarea aria-label="Python code" value={value} onChange={event => onChange(event.target.value)} />
  ),
}));

afterEach(cleanup);

describe("ScriptPanel file integration", () => {
  it("loads changed file props and saves edited content to the selected path", async () => {
    const save = vi.fn(async () => {});
    const props = {
      log: vi.fn(),
      filePath: "/project/scripts/first.py",
      initialCode: "print('first')",
      onSave: save,
    };
    const view = render(<ScriptPanel {...props} />);
    const editor = screen.getByRole("textbox", { name: "Python code" }) as HTMLTextAreaElement;
    expect(editor.value).toBe("print('first')");
    expect(screen.getByText("first.py")).toBeTruthy();

    view.rerender(<ScriptPanel {...props} filePath="/project/scripts/second.py" initialCode="print('second')" />);
    expect(editor.value).toBe("print('second')");
    expect(screen.getByText("second.py")).toBeTruthy();

    fireEvent.change(editor, { target: { value: "print('updated')" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByRole("button", { name: "Saved" });
    expect(save).toHaveBeenCalledWith("/project/scripts/second.py", "print('updated')");
  });

  it("keeps scratch execution available without a file save target", () => {
    render(<ScriptPanel log={vi.fn()} />);
    expect((screen.getByRole("textbox", { name: "Python code" }) as HTMLTextAreaElement).value).toContain("Hello from Crimson");
    expect(screen.getByRole("button", { name: "Run script" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
  });

  it("shows a Python failure and allows another run to recover", async () => {
    const runPython = vi.fn()
      .mockResolvedValueOnce({ stdout: "before error\n", error: "Traceback: ValueError" })
      .mockResolvedValueOnce({ stdout: "recovered\n", error: null });
    Object.defineProperty(window, "crimson", { value: { runPython }, configurable: true });
    render(<ScriptPanel log={vi.fn()} />);

    fireEvent.click(screen.getByRole("button", { name: "Run script" }));
    expect(await screen.findByText("Traceback: ValueError")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Run script" }));
    expect(await screen.findByText("recovered")).toBeTruthy();
    expect(runPython).toHaveBeenCalledTimes(2);
  });
});
