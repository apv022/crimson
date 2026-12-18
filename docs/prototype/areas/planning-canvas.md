# Planning Canvas

Planning Canvas edits `{ name, boxes: [{ id, x, y, note }], links: [{ from, to }] }` designs with native React and SVG. Designs are project-local at `wireframe/<name>.json`; imported JSON is validated before it replaces the canvas. The bundled `wireframe/crimson-overview.json` remains an in-memory fallback and is not copied into a project automatically.

The editor preserves the standalone Wireframe constraints: names use letters, digits, `_` or `-` (1–64 characters) and match the filename; at most 200 boxes; unique integer IDs ≥1; integer coordinates 0–4000; notes up to 2000 characters; links reference distinct existing boxes. Unknown fields are discarded on import.

Interactions: drag boxes to move them, edit notes in the box or inspector, drag either port to another box to connect, double-click empty canvas to add a box, and press Delete to remove a selected box or link. The toolbar supports design list/open, new, save (`Ctrl+S`), import and export. Use **Refresh designs** after changing the selected project.

## Project-file bridge contract

The panel uses `window.crimson.projectFiles` relative to the currently selected project root: `list("wireframe")`, `readText("wireframe/<name>.json")`, and `writeText(path, text)`. The current bridge returns list entries as `{ name, relativePath, kind }`, text from `readText`, and `void` from `writeText`; the UI normalizes those list entries before displaying JSON designs.

**Bridge limitation:** the current project-file service rejects `list("wireframe")` when that directory does not exist, and `writeText` does not create missing parent directories. The bundled overview is still available as a read-only in-memory fallback, but project save/import cannot persist until `<selected project>/wireframe/` exists. The bridge or project setup must create that directory (or add safe directory creation); this panel deliberately does not bypass the project-file API or change shared bridge/IPC code.
