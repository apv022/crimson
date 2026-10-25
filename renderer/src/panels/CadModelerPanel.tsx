import { useCallback, useEffect, useMemo, useState, type ChangeEvent } from "react";
import { Box, Circle, Download, FilePlus2, Save, Trash2 } from "lucide-react";
import { CadViewport } from "./cad/CadViewport";
import styles from "./cad/CadModelerPanel.module.css";
import { cadModelToStl } from "./cad/geometry";
import { createCadPart, emptyCadModel, MAX_CAD_PARTS, MAX_DIMENSION_MM, MIN_DIMENSION_MM, parseCadModel, serializeCadModel, type CadModel, type CadPart, type CadVector3 } from "./cad/model";

const safeName = (name: string) => /^[\w-]{1,64}$/.test(name);

function modelNames(entries: Array<{ name: string; relativePath: string; kind: "file" | "directory" }>): string[] {
  return entries.flatMap(entry => {
    if (entry.kind !== "file") return [];
    const baseName = (entry.relativePath || entry.name).replaceAll("\\", "/").split("/").at(-1) ?? "";
    return baseName.toLowerCase().endsWith(".json") ? [baseName.slice(0, -5)] : [];
  }).filter(safeName).sort((left, right) => left.localeCompare(right));
}

export function CadModelerPanel({ projectPath }: { projectPath?: string }) {
  const [model, setModel] = useState<CadModel>(emptyCadModel);
  const [modelName, setModelName] = useState("untitled");
  const [savedNames, setSavedNames] = useState<string[]>([]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [status, setStatus] = useState("Loading this project's CAD models…");
  const selectedPart = useMemo(() => model.parts.find(part => part.id === selectedId), [model.parts, selectedId]);

  useEffect(() => {
    let active = true;
    setModel(emptyCadModel());
    setModelName("untitled");
    setSavedNames([]);
    setSelectedId(null);
    setStatus("Loading this project's CAD models…");
    void (async () => {
      try {
        const names = modelNames(await window.crimson.projectFiles.list("cad"));
        if (!active) return;
        setSavedNames(names);
        const initialName = names[0];
        if (!initialName) {
          setStatus("New model · add a primitive, then save it to this project's cad/ folder.");
          return;
        }
        const parsed = parseCadModel(await window.crimson.projectFiles.readText(`cad/${initialName}.json`));
        if (!active) return;
        if (!parsed.model) throw new Error(parsed.errors.join(" · "));
        setModel(parsed.model);
        setModelName(initialName);
        setSelectedId(parsed.model.parts[0]?.id ?? null);
        setStatus(`Opened ${initialName}.json from this project.`);
      } catch (error) {
        if (active) setStatus(`CAD project files unavailable: ${messageOf(error)}. A new in-memory model is ready.`);
      }
    })();
    return () => { active = false; };
  }, [projectPath]);

  const updatePart = (id: string, update: (part: CadPart) => CadPart) => {
    setModel(current => ({ ...current, parts: current.parts.map(part => part.id === id ? update(part) : part) }));
  };

  const addPart = (kind: CadPart["kind"]) => {
    if (model.parts.length >= MAX_CAD_PARTS) {
      setStatus(`Model limit reached (${MAX_CAD_PARTS} parts).`);
      return;
    }
    const part = createCadPart(kind, model.parts);
    setModel(current => ({ ...current, parts: [...current.parts, part] }));
    setSelectedId(part.id);
    setStatus(`Added ${part.name}. Edit its dimensions and transform in the inspector.`);
  };

  const deleteSelected = () => {
    if (!selectedPart) return;
    const removedName = selectedPart.name;
    const remaining = model.parts.filter(part => part.id !== selectedPart.id);
    setModel(current => ({ ...current, parts: current.parts.filter(part => part.id !== selectedPart.id) }));
    setSelectedId(remaining[0]?.id ?? null);
    setStatus(`Deleted ${removedName}.`);
  };

  const openModel = async (event: ChangeEvent<HTMLSelectElement>) => {
    const name = event.target.value;
    if (!safeName(name)) return;
    try {
      const parsed = parseCadModel(await window.crimson.projectFiles.readText(`cad/${name}.json`));
      if (!parsed.model) throw new Error(parsed.errors.join(" · "));
      setModel(parsed.model);
      setModelName(name);
      setSelectedId(parsed.model.parts[0]?.id ?? null);
      setStatus(`Opened ${name}.json.`);
    } catch (error) {
      setStatus(`Could not open ${name}.json: ${messageOf(error)}`);
    }
  };

  const saveModel = useCallback(async () => {
    const name = modelName.trim();
    if (!safeName(name)) {
      setStatus("Model name must use 1–64 letters, numbers, underscores or hyphens.");
      return;
    }
    try {
      const contents = `${serializeCadModel(model)}\n`;
      await window.crimson.projectFiles.writeText(`cad/${name}.json`, contents);
      setModelName(name);
      setSavedNames(current => [...new Set([...current, name])].sort((left, right) => left.localeCompare(right)));
      setStatus(`Saved ${name}.json to this project's cad/ folder.`);
    } catch (error) {
      setStatus(`Save failed: ${messageOf(error)}`);
    }
  }, [model, modelName]);

  const exportStl = () => {
    try {
      const url = URL.createObjectURL(new Blob([cadModelToStl(model)], { type: "model/stl" }));
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = `${safeName(modelName) ? modelName : "model"}.stl`;
      anchor.click();
      URL.revokeObjectURL(url);
      setStatus(`Exported ${model.parts.length} solid${model.parts.length === 1 ? "" : "s"} as STL (millimetre coordinates).`);
    } catch (error) {
      setStatus(`STL export failed: ${messageOf(error)}`);
    }
  };

  const updateVector = (field: "position" | "rotation", axis: number, value: number) => {
    if (!selectedPart) return;
    updatePart(selectedPart.id, part => {
      const vector = [...part[field]] as CadVector3;
      vector[axis] = value;
      return { ...part, [field]: vector } as CadPart;
    });
  };

  const updateDimension = (key: string, value: number) => {
    if (!selectedPart) return;
    if (!Number.isFinite(value) || value < MIN_DIMENSION_MM || value > MAX_DIMENSION_MM) return;
    updatePart(selectedPart.id, part => ({ ...part, dimensions: { ...part.dimensions, [key]: value } }) as CadPart);
  };

  const startNewModel = () => {
    setModel(emptyCadModel());
    setModelName("untitled");
    setSelectedId(null);
    setStatus("New empty model · add solids and save to this project's cad/ folder.");
  };

  return <div className={`tool-page ${styles.cadRoot}`}>
    <div className="tool-heading">
      <div><div className="eyebrow">SOLID MODELING · JSCAD</div><h1>CAD Modeler</h1><p>Build editable box and cylinder solids with exact millimetre dimensions, transforms, and STL export.</p></div>
      <div className={styles.cadActions}>
        <input aria-label="Model file name" className={styles.modelName} value={modelName} onChange={event => setModelName(event.target.value)} />
        <button className="primary-button" onClick={() => void saveModel()}><Save size={13} />Save model</button>
        <button className="secondary-button" disabled={model.parts.length === 0} onClick={exportStl}><Download size={13} />Export STL</button>
      </div>
    </div>

    <div className={styles.cadToolbar}>
      <div className={styles.toolbarGroup}>
        <button className="secondary-button" onClick={startNewModel}><FilePlus2 size={13} />New</button>
        <select aria-label="Open saved CAD model" className={styles.modelPicker} value={savedNames.includes(modelName) ? modelName : ""} onChange={event => void openModel(event)}>
          <option value="">Open saved model…</option>
          {savedNames.map(name => <option value={name} key={name}>{name}.json</option>)}
        </select>
      </div>
      <div className={styles.toolbarSpacer} />
      <span className="pill">MODEL UNITS · mm</span>
      <span className="pill">{model.parts.length} / {MAX_CAD_PARTS} PARTS</span>
    </div>

    <div className={styles.cadWorkspace}>
      <CadViewport parts={model.parts} selectedId={selectedId} onSelect={setSelectedId} />
      <aside className={styles.sidePanel}>
        <section className={styles.sideSection}>
          <div className={styles.sectionHeading}><span>PARTS TREE</span><span>{model.parts.length}</span></div>
          <div className={styles.toolbarGroup}>
            <button className="secondary-button" disabled={model.parts.length >= MAX_CAD_PARTS} onClick={() => addPart("box")}><Box size={13} />Box</button>
            <button className="secondary-button" disabled={model.parts.length >= MAX_CAD_PARTS} onClick={() => addPart("cylinder")}><Circle size={13} />Cylinder</button>
          </div>
          <div className={styles.treeList} style={{ marginTop: 8 }}>
            {model.parts.map(part => <button key={part.id} type="button" className={`${styles.treeRow} ${part.id === selectedId ? styles.treeRowSelected : ""}`} onClick={() => setSelectedId(part.id)}>
              {part.kind === "box" ? <Box className={styles.treeIcon} size={14} /> : <Circle className={styles.treeIcon} size={14} />}
              <span className={styles.treeMeta}>{part.name}</span><span className={styles.treeKind}>{part.kind}</span>
            </button>)}
            {model.parts.length === 0 && <div className={styles.treeEmpty}>No solids yet. Add a primitive to begin.</div>}
          </div>
        </section>
        <div className={styles.sectionDivider} />
        <section className={styles.sideSection}>
          <div className={styles.sectionHeading}>{selectedPart ? `${selectedPart.kind.toUpperCase()} · INSPECTOR` : "INSPECTOR"}</div>
          {selectedPart ? <>
            <input aria-label="Part name" className={styles.inspectorName} value={selectedPart.name} onChange={event => updatePart(selectedPart.id, part => ({ ...part, name: event.target.value } as CadPart))} />
            <div className={styles.propertyGroup}>EXACT DIMENSIONS · mm</div>
            <div className={styles.fieldGrid}>
              {selectedPart.kind === "box" ? <>
                <DimensionInput label="Width" value={selectedPart.dimensions.width} onChange={value => updateDimension("width", value)} />
                <DimensionInput label="Depth" value={selectedPart.dimensions.depth} onChange={value => updateDimension("depth", value)} />
                <DimensionInput label="Height" value={selectedPart.dimensions.height} onChange={value => updateDimension("height", value)} />
              </> : <>
                <DimensionInput label="Diameter" value={selectedPart.dimensions.diameter} onChange={value => updateDimension("diameter", value)} />
                <DimensionInput label="Height" value={selectedPart.dimensions.height} onChange={value => updateDimension("height", value)} />
              </>}
            </div>
            <div className={styles.propertyGroup}>POSITION · mm</div>
            <div className={styles.fieldGrid}>{["X", "Y", "Z"].map((axis, index) => <VectorInput key={`position-${axis}`} label={axis} value={selectedPart.position[index]} onChange={value => updateVector("position", index, value)} />)}</div>
            <div className={styles.propertyGroup}>ROTATION · degrees</div>
            <div className={styles.fieldGrid}>{["X", "Y", "Z"].map((axis, index) => <VectorInput key={`rotation-${axis}`} label={`${axis}°`} value={selectedPart.rotation[index]} onChange={value => updateVector("rotation", index, value)} />)}</div>
            <button className={styles.deleteButton} onClick={deleteSelected}><Trash2 size={13} /> Delete selected part</button>
          </> : <div className={styles.treeEmpty}>Select a solid in the viewport or parts tree to edit its dimensions and position.</div>}
        </section>
      </aside>
    </div>

    <div className={styles.cadNotice} role="status">{status}</div>
    <p className={styles.cadFootnote}>This slice models independent parametric primitive solids with JSCAD CSG geometry. It does not yet include sketches, constraints, Boolean feature history, assemblies, or STEP export. STL is a mesh exchange format and carries no parametric history.</p>
  </div>;
}

function DimensionInput({ label, value, onChange }: { label: string; value: number; onChange: (value: number) => void }) {
  return <label className={styles.fieldLabel}>{label}<input type="number" min={MIN_DIMENSION_MM} max={MAX_DIMENSION_MM} step="any" value={value} onChange={event => onValidNumber(event.target.value, onChange, MIN_DIMENSION_MM, MAX_DIMENSION_MM)} /></label>;
}

function VectorInput({ label, value, onChange }: { label: string; value: number; onChange: (value: number) => void }) {
  return <label className={styles.fieldLabel}>{label}<input type="number" step="any" value={value} onChange={event => onValidNumber(event.target.value, onChange)} /></label>;
}

function onValidNumber(raw: string, onChange: (value: number) => void, minimum = -1_000_000, maximum = 1_000_000) {
  const value = Number(raw);
  if (raw.trim() && Number.isFinite(value) && value >= minimum && value <= maximum) onChange(value);
}

function messageOf(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
