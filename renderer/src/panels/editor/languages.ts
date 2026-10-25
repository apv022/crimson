import { css } from "@codemirror/lang-css";
import { cpp } from "@codemirror/lang-cpp";
import { html } from "@codemirror/lang-html";
import { javascript } from "@codemirror/lang-javascript";
import { json } from "@codemirror/lang-json";
import { python } from "@codemirror/lang-python";
import type { Extension } from "@codemirror/state";

export type EditorLanguage = {
  label: string;
  extensions: Extension[];
};

const plainText: EditorLanguage = { label: "Plain text", extensions: [] };

const languages: Record<string, EditorLanguage> = {
  js: { label: "JavaScript", extensions: [javascript()] },
  jsx: { label: "JavaScript (JSX)", extensions: [javascript({ jsx: true })] },
  mjs: { label: "JavaScript", extensions: [javascript()] },
  cjs: { label: "JavaScript", extensions: [javascript()] },
  ts: { label: "TypeScript", extensions: [javascript({ typescript: true })] },
  tsx: { label: "TypeScript (TSX)", extensions: [javascript({ typescript: true, jsx: true })] },
  json: { label: "JSON", extensions: [json()] },
  jsonc: { label: "JSON", extensions: [json()] },
  html: { label: "HTML", extensions: [html()] },
  htm: { label: "HTML", extensions: [html()] },
  css: { label: "CSS", extensions: [css()] },
  py: { label: "Python", extensions: [python()] },
  c: { label: "C / C++", extensions: [cpp()] },
  cc: { label: "C / C++", extensions: [cpp()] },
  cpp: { label: "C / C++", extensions: [cpp()] },
  cxx: { label: "C / C++", extensions: [cpp()] },
  h: { label: "C / C++", extensions: [cpp()] },
  hh: { label: "C / C++", extensions: [cpp()] },
  hpp: { label: "C / C++", extensions: [cpp()] },
  hxx: { label: "C / C++", extensions: [cpp()] },
};

/** Resolve a file extension to its CodeMirror language, defaulting to plain text. */
export function languageForFile(filePath?: string): EditorLanguage {
  const fileName = filePath?.split(/[\\/]/).pop() ?? "";
  const extension = fileName.includes(".") ? fileName.split(".").pop()?.toLowerCase() : "";
  return (extension && languages[extension]) || plainText;
}
