import { useLayoutEffect, useRef, useState } from "react";
import type { KeyboardEvent } from "react";
import CodeMirror from "@uiw/react-codemirror";
import { Save } from "lucide-react";
import styles from "./TextEditorPanel.module.css";
import editorStyles from "./editor/CodeMirrorScroll.module.css";
import { languageForFile } from "./editor/languages";

export type TextEditorPanelProps = {
  filePath?: string;
  initialCode?: string;
  onSave?: (filePath: string, contents: string) => Promise<void>;
};

export function TextEditorPanel({ filePath, initialCode, onSave }: TextEditorPanelProps) {
  const initialContents = initialCode ?? "";
  const documentKey = `${filePath ?? "untitled"}:${initialCode ?? ""}`;
  const activeDocument = useRef(documentKey);
  const [code, setCode] = useState(initialContents);
  const [savedCode, setSavedCode] = useState(initialContents);
  const [saving, setSaving] = useState(false);
  const [feedback, setFeedback] = useState<{ message: string; error: boolean } | null>(null);
  const modified = code !== savedCode;
  const canSave = Boolean(filePath && onSave);
  const fileName = filePath?.split(/[\\/]/).pop() || "Untitled";
  const language = languageForFile(filePath);

  useLayoutEffect(() => {
    activeDocument.current = documentKey;
    const contents = initialCode ?? "";
    setCode(contents);
    setSavedCode(contents);
    setSaving(false);
    setFeedback(null);
  }, [documentKey, filePath, initialCode]);

  const save = async () => {
    if (!filePath || !onSave || saving) return;
    const path = filePath;
    const contents = code;
    const savedDocument = documentKey;
    setSaving(true);
    setFeedback(null);
    try {
      await onSave(path, contents);
      // Do not let a save completing for the previous selection mark this buffer saved.
      if (activeDocument.current === savedDocument) {
        setSavedCode(contents);
        setFeedback({ message: `Saved ${path.split(/[\\/]/).pop() || path}.`, error: false });
      }
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error);
      if (activeDocument.current === savedDocument) setFeedback({ message: `Could not save ${fileName}: ${message}`, error: true });
    } finally {
      if (activeDocument.current === savedDocument) setSaving(false);
    }
  };

  const handleKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "s") {
      event.preventDefault();
      void save();
    }
  };

  return <section className={`tool-page ${styles.page}`} aria-label="General text editor">
    <header className={styles.heading}>
      <div>
        <div className="eyebrow">TEXT EDITOR</div>
        <h1>General Text Editor</h1>
        <p>Edit project text and source files. This editor does not execute code.</p>
      </div>
      {canSave && <div className={styles.actions}>
        <button className="secondary-button" disabled={saving || !modified} onClick={() => void save()}>
          <Save size={13} aria-hidden="true" />{saving ? "Saving…" : "Save"}
        </button>
      </div>}
    </header>

    <div className={styles.frame} onKeyDown={handleKeyDown}>
      <div className={styles.tab}>
        <span className={styles.dot} aria-hidden="true" />
        <span className={styles.fileName} title={filePath || "Untitled text"}>{fileName}</span>
        <span className={styles.indicators}>
          <span>{language.label}</span>
          <span className={modified ? styles.modified : undefined} aria-label={modified ? "Unsaved changes" : "No unsaved changes"}>
            {modified ? "Modified" : "Saved"}
          </span>
        </span>
      </div>
      <div className={styles.editor}>
        <CodeMirror
          key={documentKey}
          className={editorStyles.editor}
          value={code}
          height="100%"
          extensions={language.extensions}
          onChange={value => {
            setCode(value);
            setFeedback(null);
          }}
          basicSetup={{ lineNumbers: true, foldGutter: true, highlightActiveLine: true }}
          aria-label="Text editor contents"
        />
      </div>
    </div>
    <div className={`${styles.status}${feedback?.error ? ` ${styles.error}` : ""}`} role={feedback ? (feedback.error ? "alert" : "status") : "status"}>
      {feedback?.message ?? (canSave
        ? "Press Ctrl+S or Cmd+S to save."
        : filePath
          ? "Saving is unavailable because no save handler was provided."
          : "Untitled text — select a project file to save this buffer.")}
    </div>
    <p className={styles.footnote}>Text and source files are edited only; use the Python IDE to run Python scripts.</p>
  </section>;
}
