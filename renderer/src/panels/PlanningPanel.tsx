import { useCallback, useEffect, useMemo, useRef, useState, type ChangeEvent, type MouseEvent as ReactMouseEvent, type PointerEvent as ReactPointerEvent } from "react";
import bundledOverview from "../../../wireframe/crimson-overview.json";
import styles from "./planning/PlanningCanvas.module.css";
import { nextBoxId, safeDesignName, validateDesign, type PlanningBox, type PlanningDesign } from "./planning/model";

const WORLD_SIZE = 4200;
const BOX_WIDTH = 180;
const BOX_HEIGHT = 132;
const FALLBACK_NAME = "crimson-overview";
const FALLBACK_DESIGN = bundledOverview as PlanningDesign;

// Project-file operations are relative to the selected project's root.
type ProjectFilesApi = {
  list: (directory: string) => Promise<Array<{ name: string; relativePath: string; kind: "file" | "directory" }>>;
  readText: (path: string) => Promise<string>;
  writeText: (path: string, contents: string) => Promise<void>;
};

type Gesture =
  | { type: "move"; id: number; startX: number; startY: number; boxX: number; boxY: number }
  | { type: "link"; id: number; side: "left" | "right"; x: number; y: number }
  | null;

function getProjectFiles(): ProjectFilesApi | undefined {
  return (window.crimson as typeof window.crimson & { projectFiles?: ProjectFilesApi }).projectFiles;
}

function filePath(name: string): string {
  return `wireframe/${name}.json`;
}

function normaliseFileNames(result: unknown): string[] {
  if (!Array.isArray(result)) return [];
  return result.flatMap(entry => {
    if (entry && typeof entry === "object") {
      const item = entry as { name?: unknown; relativePath?: unknown; kind?: unknown };
      if (item.kind && item.kind !== "file") return [];
      entry = typeof item.relativePath === "string" ? item.relativePath : item.name;
    }
    if (typeof entry !== "string") return [];
    const name = entry.replaceAll("\\", "/").split("/").at(-1) ?? "";
    return name.toLowerCase().endsWith(".json") ? [name.slice(0, -5)] : [];
  }).filter(name => safeDesignName(name));
}

export function PlanningPanel() {
  const rootRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLDivElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const [design, setDesign] = useState<PlanningDesign>(FALLBACK_DESIGN);
  const [designNames, setDesignNames] = useState<string[]>([FALLBACK_NAME]);
  const [savedDesignNames, setSavedDesignNames] = useState<string[]>([]);
  const [currentName, setCurrentName] = useState(FALLBACK_NAME);
  const [selectedBox, setSelectedBox] = useState<number | null>(null);
  const [selectedLink, setSelectedLink] = useState<number | null>(null);
  const [gesture, setGesture] = useState<Gesture>(null);
  const [status, setStatus] = useState("Bundled overview · unsaved project fallback");

  const boxById = useMemo(() => new Map(design.boxes.map(box => [box.id, box])), [design.boxes]);
  const selectedNode = selectedBox == null ? undefined : boxById.get(selectedBox);
  const selectedConnection = selectedLink == null ? undefined : design.links[selectedLink];

  const worldPoint = useCallback((clientX: number, clientY: number) => {
    const canvas = canvasRef.current;
    if (!canvas) return { x: 0, y: 0 };
    const rect = canvas.getBoundingClientRect();
    return {
      x: clientX - rect.left + canvas.scrollLeft,
      y: clientY - rect.top + canvas.scrollTop,
    };
  }, []);

  const refreshDesignList = useCallback(async () => {
    const api = getProjectFiles();
    if (!api) {
      setDesignNames([FALLBACK_NAME]);
      setSavedDesignNames([]);
      setStatus("Project file API unavailable; showing bundled fallback only.");
      return;
    }
    try {
      const files = normaliseFileNames(await api.list("wireframe"));
      setSavedDesignNames(files);
      setDesignNames([...new Set([...files, FALLBACK_NAME])].sort((a, b) => a.localeCompare(b)));
      setStatus(`Found ${files.length} project design${files.length === 1 ? "" : "s"}.`);
    } catch (error) {
      setDesignNames([FALLBACK_NAME]);
      setSavedDesignNames([]);
      setStatus(`Could not list this project's wireframe folder: ${error instanceof Error ? error.message : String(error)}`);
    }
  }, []);

  const openDesign = useCallback(async (name: string) => {
    if (!safeDesignName(name)) {
      setStatus("Design name is invalid.");
      return;
    }
    try {
      const api = getProjectFiles();
      const exists = savedDesignNames.includes(name);
      const contents = exists && api ? await api.readText(filePath(name)) : null;
      const raw = contents == null
        ? name === FALLBACK_NAME ? FALLBACK_DESIGN : null
        : JSON.parse(contents) as unknown;
      if (!raw) {
        setStatus(`Could not find ${name}.json in this project's wireframe folder.`);
        return;
      }
      const result = validateDesign(raw, `${name}.json`);
      if (!result.design) {
        setStatus(`Could not open ${name}: ${result.errors.join(" · ")}`);
        return;
      }
      setDesign(result.design);
      setCurrentName(name);
      setSelectedBox(null);
      setSelectedLink(null);
      setStatus(name === FALLBACK_NAME && !exists ? "Opened bundled overview fallback." : `Opened ${name}.`);
    } catch (error) {
      setStatus(`Open failed: ${error instanceof Error ? error.message : String(error)}`);
    }
  }, [savedDesignNames]);

  useEffect(() => {
    let active = true;
    void (async () => {
      try {
        const api = getProjectFiles();
        if (!api) {
          setStatus("Project file API unavailable; showing bundled overview fallback.");
          return;
        }
        const files = normaliseFileNames(await api.list("wireframe"));
        if (!active) return;
        const names = [...new Set([...files, FALLBACK_NAME])].sort((a, b) => a.localeCompare(b));
        setSavedDesignNames(files);
        setDesignNames(names);
        const initial = files.includes(FALLBACK_NAME) ? FALLBACK_NAME : files[0] ?? FALLBACK_NAME;
        const contents = files.includes(initial) ? await api.readText(filePath(initial)) : null;
        if (!active) return;
        if (contents == null) {
          setDesign(FALLBACK_DESIGN);
          setCurrentName(FALLBACK_NAME);
          setStatus("Bundled overview · save a copy to this project");
          return;
        }
        const result = validateDesign(JSON.parse(contents) as unknown, `${initial}.json`);
        if (!result.design) throw new Error(result.errors.join(" · "));
        setDesign(result.design);
        setCurrentName(initial);
        setStatus(`Opened ${initial}.`);
      } catch (error) {
        if (active) {
          setStatus(`Project designs unavailable; showing bundled overview (${error instanceof Error ? error.message : String(error)}).`);
        }
      }
    })();
    return () => { active = false; };
  }, []);

  const saveDesign = useCallback(async () => {
    const name = currentName.trim();
    if (!safeDesignName(name)) {
      setStatus("Enter a design name using letters, digits, - or _ (max 64).");
      return;
    }
    const api = getProjectFiles();
    if (!api) {
      setStatus("Cannot save: project file API unavailable.");
      return;
    }
    const candidate = { ...design, name };
    const result = validateDesign(candidate, `${name}.json`);
    if (!result.design) {
      setStatus(`Save rejected: ${result.errors.join(" · ")}`);
      return;
    }
    try {
      await api.writeText(filePath(name), `${JSON.stringify(result.design, null, 2)}\n`);
      setDesign(result.design);
      setSavedDesignNames(previous => [...new Set([...previous, name])].sort((a, b) => a.localeCompare(b)));
      setDesignNames(previous => [...new Set([...previous, name])].sort((a, b) => a.localeCompare(b)));
      setStatus(`Saved ${name}.json to this project's wireframe folder.`);
    } catch (error) {
      setStatus(`Save failed: ${error instanceof Error ? error.message : String(error)}`);
    }
  }, [currentName, design]);

  const startNewDesign = () => {
    setDesign({ name: "", boxes: [], links: [] });
    setCurrentName("");
    setSelectedBox(null);
    setSelectedLink(null);
    setStatus("New empty design · enter a name and save.");
  };

  const addBox = (x: number, y: number) => {
    if (design.boxes.length >= 200) {
      setStatus("Cannot add a box: the limit is 200.");
      return;
    }
    const box: PlanningBox = {
      id: nextBoxId(design.boxes),
      x: Math.max(0, Math.min(4000, Math.round(x))),
      y: Math.max(0, Math.min(4000, Math.round(y))),
      note: "",
    };
    setDesign(previous => ({ ...previous, boxes: [...previous.boxes, box] }));
    setSelectedBox(box.id);
    setSelectedLink(null);
    rootRef.current?.focus({ preventScroll: true });
  };

  const deleteSelection = useCallback(() => {
    if (selectedBox != null) {
      setDesign(previous => ({
        ...previous,
        boxes: previous.boxes.filter(box => box.id !== selectedBox),
        links: previous.links.filter(link => link.from !== selectedBox && link.to !== selectedBox),
      }));
      setSelectedBox(null);
      setStatus(`Deleted box ${selectedBox} and its links.`);
    } else if (selectedLink != null) {
      setDesign(previous => ({ ...previous, links: previous.links.filter((_, index) => index !== selectedLink) }));
      setSelectedLink(null);
      setStatus("Deleted selected link.");
    }
  }, [selectedBox, selectedLink]);

  useEffect(() => {
    const handleKeys = (event: KeyboardEvent) => {
      const root = rootRef.current;
      if (!root || !root.contains(document.activeElement)) return;
      const target = event.target as HTMLElement;
      const typing = target.isContentEditable || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName);
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "s") {
        event.preventDefault();
        void saveDesign();
      } else if (!typing && (event.key === "Delete" || event.key === "Backspace")) {
        event.preventDefault();
        deleteSelection();
      }
    };
    window.addEventListener("keydown", handleKeys);
    return () => window.removeEventListener("keydown", handleKeys);
  }, [deleteSelection, saveDesign]);

  const handleCanvasDoubleClick = (event: ReactMouseEvent<HTMLDivElement>) => {
    const target = event.target as HTMLElement;
    if (target.closest("[data-box-id]") || target.closest("path")) return;
    const point = worldPoint(event.clientX, event.clientY);
    addBox(point.x - BOX_WIDTH / 2, point.y - 30);
  };

  const startBoxGesture = (event: ReactPointerEvent<HTMLDivElement>, box: PlanningBox) => {
    const target = event.target as HTMLElement;
    if (target.closest("textarea")) return;
    event.preventDefault();
    event.stopPropagation();
    rootRef.current?.focus({ preventScroll: true });
    setSelectedBox(box.id);
    setSelectedLink(null);
    const point = worldPoint(event.clientX, event.clientY);
    const port = target.closest<HTMLElement>("[data-port]");
    if (port) {
      setGesture({ type: "link", id: box.id, side: port.dataset.port === "left" ? "left" : "right", x: point.x, y: point.y });
      return;
    }
    setGesture({ type: "move", id: box.id, startX: point.x, startY: point.y, boxX: box.x, boxY: box.y });
  };

  useEffect(() => {
    if (!gesture) return;
    const move = (event: PointerEvent) => {
      const point = worldPoint(event.clientX, event.clientY);
      if (gesture.type === "move") {
        const x = Math.round(Math.max(0, Math.min(4000, gesture.boxX + point.x - gesture.startX)));
        const y = Math.round(Math.max(0, Math.min(4000, gesture.boxY + point.y - gesture.startY)));
        setDesign(previous => ({ ...previous, boxes: previous.boxes.map(box => box.id === gesture.id ? { ...box, x, y } : box) }));
      } else {
        setGesture(previous => previous?.type === "link" ? { ...previous, x: point.x, y: point.y } : previous);
      }
    };
    const end = (event: PointerEvent) => {
      if (gesture.type === "link") {
        const target = document.elementFromPoint(event.clientX, event.clientY)?.closest<HTMLElement>("[data-box-id]");
        const to = Number(target?.dataset.boxId);
        if (target && to !== gesture.id && boxById.has(to)) {
          const duplicate = design.links.some(link => link.from === gesture.id && link.to === to);
          if (!duplicate) {
            setDesign(previous => ({ ...previous, links: [...previous.links, { from: gesture.id, to }] }));
            setStatus(`Linked ${gesture.id} → ${to}.`);
          } else setStatus("Those boxes are already linked.");
        }
      }
      setGesture(null);
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", end);
    return () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", end);
    };
  }, [boxById, design.links, gesture, worldPoint]);

  const changeNote = (id: number, note: string) => {
    setDesign(previous => ({ ...previous, boxes: previous.boxes.map(box => box.id === id ? { ...box, note: note.slice(0, 2000) } : box) }));
  };

  const exportDesign = () => {
    const name = currentName.trim() || FALLBACK_NAME;
    const candidate = { ...design, name };
    const result = validateDesign(candidate, `${name}.json`);
    if (!result.design) {
      setStatus(`Export rejected: ${result.errors.join(" · ")}`);
      return;
    }
    const url = URL.createObjectURL(new Blob([`${JSON.stringify(result.design, null, 2)}\n`], { type: "application/json" }));
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = `${name}.json`;
    anchor.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
    setStatus(`Exported ${name}.json.`);
  };

  const importDesign = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    try {
      const raw = JSON.parse(await file.text()) as unknown;
      const result = validateDesign(raw, file.name);
      if (!result.design) {
        setStatus(`Import rejected: ${result.errors.join(" · ")}`);
        return;
      }
      setDesign(result.design);
      setCurrentName(result.design.name);
      setSelectedBox(null);
      setSelectedLink(null);
      setStatus(`Imported ${result.design.name}; saving to this project…`);
      const api = getProjectFiles();
      if (!api) {
        setStatus("Imported in memory; cannot save because the project file API is unavailable.");
        return;
      }
      await api.writeText(filePath(result.design.name), `${JSON.stringify(result.design, null, 2)}\n`);
      setSavedDesignNames(previous => [...new Set([...previous, result.design!.name])].sort((a, b) => a.localeCompare(b)));
      setDesignNames(previous => [...new Set([...previous, result.design!.name])].sort((a, b) => a.localeCompare(b)));
      setStatus(`Imported and saved ${result.design.name}.json.`);
    } catch (error) {
      setStatus(`Import failed: ${error instanceof Error ? error.message : String(error)}`);
    }
  };

  const port = (box: PlanningBox, side: "left" | "right") => ({
    x: box.x + (side === "right" ? BOX_WIDTH : 0),
    y: box.y + BOX_HEIGHT / 2,
  });

  return (
    <div className={`${styles.page} tool-page planning-page`} ref={rootRef} tabIndex={0}>
      <div className="tool-heading">
        <div><div className="eyebrow">SYSTEM MAP</div><h1>Planning Canvas</h1><p>Map workflows with editable nodes and connections.</p></div>
        <span className="pill">{design.boxes.length} nodes · {design.links.length} flows</span>
      </div>
      <div className={styles.toolbar}>
        <label className={styles.nameLabel}>
          <span className="panel-overline">DESIGN</span>
          <input aria-label="Design name" value={currentName} onChange={event => setCurrentName(event.target.value)} placeholder="design-name" maxLength={64} />
        </label>
        <button type="button" onClick={() => void saveDesign()}>Save <kbd>Ctrl+S</kbd></button>
        <button type="button" onClick={startNewDesign}>New</button>
        <button type="button" onClick={() => void refreshDesignList()}>Refresh designs</button>
        <button type="button" onClick={() => fileInputRef.current?.click()}>Import</button>
        <button type="button" onClick={exportDesign}>Export</button>
        <button type="button" onClick={deleteSelection} disabled={selectedBox == null && selectedLink == null}>Delete selected</button>
        <input ref={fileInputRef} className={styles.fileInput} type="file" accept=".json,application/json" aria-label="Import design JSON" onChange={event => void importDesign(event)} />
        <span className={styles.status} role="status">{status}</span>
      </div>
      <div className={styles.layout}>
        <aside className={styles.designs} aria-label="Saved designs">
          <div className={styles.sectionHeading}>DESIGNS</div>
          <div className={styles.designList}>
            {designNames.map(name => <button key={name} type="button" className={name === currentName ? styles.activeDesign : ""} onClick={() => void openDesign(name)}>{name}{name === FALLBACK_NAME && !getProjectFiles() ? <small>bundled</small> : null}</button>)}
          </div>
          <button type="button" className={styles.newButton} onClick={startNewDesign}>＋ New design</button>
        </aside>
        <div className={styles.canvasFrame}>
          <div className={styles.canvas} ref={canvasRef} onDoubleClick={handleCanvasDoubleClick} onPointerDown={event => {
            const target = event.target as HTMLElement;
            if (target === event.currentTarget || target.tagName.toLowerCase() === "svg") {
              setSelectedBox(null);
              setSelectedLink(null);
            }
          }} aria-label="Planning canvas">
            <div className={styles.world}>
            <svg className={styles.links} width={WORLD_SIZE} height={WORLD_SIZE} viewBox={`0 0 ${WORLD_SIZE} ${WORLD_SIZE}`} aria-label="Design connections">
              <defs><marker id="planning-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M 0 0 L 10 5 L 0 10 z" /></marker></defs>
              {design.links.map((link, index) => {
                const from = boxById.get(link.from);
                const to = boxById.get(link.to);
                if (!from || !to) return null;
                const a = port(from, "right");
                const b = port(to, "left");
                const curve = Math.max(64, Math.abs(b.x - a.x) * 0.42);
                return <path key={`${link.from}-${link.to}-${index}`} d={`M ${a.x} ${a.y} C ${a.x + curve} ${a.y}, ${b.x - curve} ${b.y}, ${b.x} ${b.y}`} className={selectedLink === index ? styles.selectedLink : styles.link} markerEnd="url(#planning-arrow)" onPointerDown={event => { event.stopPropagation(); setSelectedBox(null); setSelectedLink(index); rootRef.current?.focus({ preventScroll: true }); }} />;
              })}
              {gesture?.type === "link" ? (() => {
                const box = boxById.get(gesture.id);
                if (!box) return null;
                const start = port(box, gesture.side);
                const direction = gesture.side === "right" ? 1 : -1;
                return <path className={styles.temporaryLink} d={`M ${start.x} ${start.y} C ${start.x + direction * 80} ${start.y}, ${gesture.x - direction * 80} ${gesture.y}, ${gesture.x} ${gesture.y}`} />;
              })() : null}
            </svg>
            {design.boxes.map(box => (
              <div
                key={box.id}
                data-box-id={box.id}
                className={`${styles.box} ${selectedBox === box.id ? styles.selectedBox : ""}`}
                style={{ left: box.x, top: box.y }}
                onPointerDown={event => startBoxGesture(event, box)}
              >
                <div className={styles.boxTitle}>BOX {box.id}</div>
                <textarea aria-label={`Note for box ${box.id}`} value={box.note} maxLength={2000} placeholder="Add notes…" onChange={event => changeNote(box.id, event.target.value)} />
                <button type="button" data-port="left" className={`${styles.port} ${styles.leftPort}`} aria-label={`Connect from box ${box.id} left port`} />
                <button type="button" data-port="right" className={`${styles.port} ${styles.rightPort}`} aria-label={`Connect from box ${box.id} right port`} />
              </div>
            ))}
            {design.boxes.length === 0 ? <div className={styles.emptyHint}>Double-click empty canvas to add a box.</div> : null}
            </div>
          </div>
          <div className={styles.canvasHint}>Double-click empty space: add box · drag box: move · drag a port to connect · Delete: remove selection</div>
        </div>
        <aside className={styles.inspector}>
          <div className={styles.sectionHeading}>{selectedNode ? "SELECTED NODE" : selectedConnection ? "SELECTED LINK" : "INSPECTOR"}</div>
          {selectedNode ? <>
            <h2>Box {selectedNode.id}</h2>
            <label className={styles.noteEditor}>Note<textarea aria-label="Selected node note" value={selectedNode.note} maxLength={2000} onChange={event => changeNote(selectedNode.id, event.target.value)} placeholder="Describe this step…" /></label>
            <div className={styles.coordinates}>x {selectedNode.x} · y {selectedNode.y}</div>
          </> : selectedConnection ? <>
            <h2>{selectedConnection.from} → {selectedConnection.to}</h2>
            <p>Flow connection. Select it and press Delete to remove.</p>
          </> : <p>Select a node or link to inspect it. Edit notes directly on a node or here.</p>}
        </aside>
      </div>
    </div>
  );
}
