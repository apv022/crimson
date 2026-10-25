/** @vitest-environment jsdom */
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { TextEditorPanel } from "../renderer/src/panels/TextEditorPanel";
import { languageForFile } from "../renderer/src/panels/editor/languages";

vi.mock("@uiw/react-codemirror", () => ({
  default: ({ value, onChange, ...props }: { value: string; onChange: (value: string) => void; "aria-label"?: string }) => (
    <textarea aria-label={props["aria-label"]} value={value} onChange={event => onChange(event.target.value)} />
  ),
}));

afterEach(cleanup);

describe("languageForFile", () => {
  it.each([
    ["src/app.JSX", "JavaScript (JSX)"],
    ["src/app.ts", "TypeScript"],
    ["config.json", "JSON"],
    ["index.html", "HTML"],
    ["styles.css", "CSS"],
    ["solver.py", "Python"],
    ["src/main.cpp", "C / C++"],
    ["README.md", "Plain text"],
    [undefined, "Plain text"],
  ])("maps %s to %s", (path, expected) => {
    expect(languageForFile(path).label).toBe(expected);
  });
});

describe("TextEditorPanel", () => {
  it("loads the selected project file, tracks edits, and saves its current contents", async () => {
    const onSave = vi.fn(async () => {});
    const props = { filePath: "/project/src/main.cpp", initialCode: "int main() {}", onSave };
    const view = render(<TextEditorPanel {...props} />);
    const editor = screen.getByRole("textbox", { name: "Text editor contents" }) as HTMLTextAreaElement;

    expect(editor.value).toBe("int main() {}");
    expect(screen.getByText("main.cpp")).toBeTruthy();
    expect(screen.getByText("C / C++")).toBeTruthy();
    expect(screen.getByText("Saved", { selector: "span" })).toBeTruthy();

    fireEvent.change(editor, { target: { value: "int main() { return 1; }" } });
    expect(screen.getByText("Modified")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect((await screen.findByRole("status")).textContent).toContain("Saved main.cpp.");
    expect(onSave).toHaveBeenCalledWith("/project/src/main.cpp", "int main() { return 1; }");
    expect(screen.getByText("Saved", { selector: "span" })).toBeTruthy();

    view.rerender(<TextEditorPanel {...props} filePath="/project/config.json" initialCode="{}" />);
    expect((screen.getByRole("textbox", { name: "Text editor contents" }) as HTMLTextAreaElement).value).toBe("{}");
    expect(screen.getByText("config.json")).toBeTruthy();
    expect(screen.getByText("JSON")).toBeTruthy();
  });

  it("saves with Ctrl/Cmd+S and shows a useful error when saving fails", async () => {
    const onSave = vi.fn(async () => { throw new Error("permission denied"); });
    render(<TextEditorPanel filePath="notes.txt" initialCode="before" onSave={onSave} />);
    const editor = screen.getByRole("textbox", { name: "Text editor contents" });
    fireEvent.change(editor, { target: { value: "after" } });
    fireEvent.keyDown(editor, { key: "s", ctrlKey: true });

    expect((await screen.findByRole("alert")).textContent).toContain("Could not save notes.txt: permission denied");
    expect(onSave).toHaveBeenCalledWith("notes.txt", "after");
    expect(screen.getByText("Modified")).toBeTruthy();
  });

  it("provides an editable untitled buffer without claiming it can be saved", () => {
    render(<TextEditorPanel />);
    const editor = screen.getByRole("textbox", { name: "Text editor contents" }) as HTMLTextAreaElement;
    expect(editor.value).toBe("");
    fireEvent.change(editor, { target: { value: "draft text" } });
    expect(screen.getByText("Untitled")).toBeTruthy();
    expect(screen.getByText("Modified")).toBeTruthy();
    expect(screen.getByText(/select a project file to save this buffer/)).toBeTruthy();
  });
});
