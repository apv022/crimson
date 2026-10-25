import { useEffect, useState } from "react";
import CodeMirror from "@uiw/react-codemirror";
import { python } from "@codemirror/lang-python";
import { Play, Save } from "lucide-react";
import styles from "./ScriptPanel.module.css";
import editorStyles from "./editor/CodeMirrorScroll.module.css";

const SCRATCH_CODE = "import math\nprint('Hello from Crimson')\nprint(math.sqrt(144))";

type ScriptPanelProps = {
  log: (text: string) => void;
  filePath?: string;
  initialCode?: string;
  onSave?: (filePath: string, contents: string) => Promise<void>;
};

export function ScriptPanel({ log, filePath, initialCode, onSave }: ScriptPanelProps) {
  const [code, setCode] = useState(initialCode ?? SCRATCH_CODE);
  const [savedCode, setSavedCode] = useState(initialCode ?? SCRATCH_CODE);
  const [running, setRunning] = useState(false);
  const [saving, setSaving] = useState(false);
  const [execution, setExecution] = useState<{ stdout: string; error?: string } | null>(null);
  const [saveError, setSaveError] = useState("");

  useEffect(() => {
    const contents = initialCode ?? (filePath ? "" : SCRATCH_CODE);
    setCode(contents);
    setSavedCode(contents);
    setExecution(null);
    setSaveError("");
  }, [filePath, initialCode]);

  const execute = async () => {
    setRunning(true);
    setExecution(null);
    try {
      const result = await window.crimson.runPython(code);
      setExecution(result);
      if (result.error) log(`Python error: ${result.error}`);
      else log(result.stdout || "Python cell completed.");
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error);
      setExecution({ stdout: "", error: message });
      log(`Python execution failed: ${message}`);
    } finally {
      setRunning(false);
    }
  };

  const save = async () => {
    if (!filePath || !onSave || saving) return;
    setSaving(true);
    setSaveError("");
    try {
      await onSave(filePath, code);
      setSavedCode(code);
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error);
      setSaveError(message);
      log(`Could not save ${filePath}: ${message}`);
    } finally {
      setSaving(false);
    }
  };

  const fileName = filePath?.split(/[\\/]/).pop() || "scratch.py";
  const modified = code !== savedCode;

  return <div className={`tool-page script-page ${styles.page}`}>
    <div className={`tool-heading ${styles.heading}`}>
      <div>
        <div className="eyebrow">SCRIPTING</div>
        <h1>Python IDE</h1>
        <p>Write and run code in a persistent Python workspace.</p>
      </div>
      <div style={{ display: "flex", gap: 8 }}>
        {filePath && onSave && <button className="secondary-button" disabled={saving || !modified} onClick={save}>
          <Save size={13} />{saving ? "Saving…" : modified ? "Save" : "Saved"}
        </button>}
        <button className="primary-button" disabled={running} onClick={execute}>
          <Play size={14} />{running ? "Running…" : "Run script"}
        </button>
      </div>
    </div>
    <div className={`editor-frame ${styles.frame}`}>
      <div className={`editor-tab ${styles.tab}`}>
        <span className="file-dot" />{fileName}
        <span className="editor-tab-hint">{modified ? "Unsaved changes" : "Python"}</span>
      </div>
      <div className={styles.editorRegion}>
        <CodeMirror className={editorStyles.editor} value={code} height="100%" extensions={[python()]} onChange={setCode} basicSetup={{ lineNumbers: true, foldGutter: true, highlightActiveLine: true }} />
      </div>
    </div>
    {execution && <section aria-label="Execution output" aria-live="polite" style={{ maxHeight: 160, overflow: "auto", marginTop: 10, padding: 10, border: "1px solid var(--border)", borderRadius: 6, background: "var(--surface)" }}>
      <div style={{ color: execution.error ? "#f06c75" : "var(--muted)", fontSize: 10, fontWeight: 700, marginBottom: 6 }}>
        {execution.error ? "Execution failed — the kernel is still available; fix the code and run again." : "Execution output"}
      </div>
      {execution.stdout && <pre style={{ margin: 0, whiteSpace: "pre-wrap", overflowWrap: "anywhere", color: "var(--text)", font: "10px/1.5 'DM Mono', monospace" }}>{execution.stdout}</pre>}
      {execution.error && <pre role="alert" style={{ margin: 0, whiteSpace: "pre-wrap", overflowWrap: "anywhere", color: "#f06c75", font: "10px/1.5 'DM Mono', monospace" }}>{execution.error}</pre>}
      {!execution.error && !execution.stdout && <div style={{ color: "var(--soft)", fontSize: 10 }}>Completed with no output.</div>}
    </section>}
    {saveError && <div role="alert" style={{ marginTop: 8, color: "#f06c75", fontSize: 10 }}>Save failed: {saveError}</div>}
    <div className={`tool-footnote ${styles.footnote}`}>Python runs in a persistent local process with your user permissions; it is not sandboxed. Only run trusted code.</div>
  </div>;
}
