import { useEffect, useMemo, useRef, useState } from "react";
import type { ReactNode } from "react";
import { AlertCircle, ChevronDown, ChevronRight, FileCode2, FileText, Folder, FolderOpen, RefreshCw, Search } from "lucide-react";
import { TOOLS, type ToolId } from "../app/tools";

type ProjectEntry = { name: string; relativePath: string; kind: "file" | "directory" };

export function ProjectPanel({
  projectPath,
  selectTool,
  onOpenProject,
  selectedFilePath,
  onSelectFile,
  onOpenFile,
}: {
  projectPath: string;
  selectTool: (tool: ToolId) => void;
  onOpenProject: () => void;
  selectedFilePath: string | null;
  onSelectFile: (relativePath: string) => void;
  onOpenFile: (relativePath: string) => void;
}) {
  const [entriesByDirectory, setEntriesByDirectory] = useState<Record<string, ProjectEntry[]>>({});
  const [searchEntries, setSearchEntries] = useState<Record<string, ProjectEntry[]>>({});
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set([""]));
  const [query, setQuery] = useState("");
  const [loading, setLoading] = useState(true);
  const [searching, setSearching] = useState(false);
  const [error, setError] = useState("");
  const [refreshTick, setRefreshTick] = useState(0);
  const searchGeneration = useRef(0);
  const rootName = projectPath.split(/[\\/]/).filter(Boolean).pop() || "No project selected";

  useEffect(() => {
    let cancelled = false;
    searchGeneration.current += 1;
    setEntriesByDirectory({});
    setSearchEntries({});
    setExpanded(new Set([""]));
    setError("");
    setLoading(true);
    if (!projectPath) { setLoading(false); return; }
    window.crimson.projectFiles.list().then(entries => {
      if (!cancelled) setEntriesByDirectory({ "": entries });
    }).catch(reason => {
      if (!cancelled) setError(reason instanceof Error ? reason.message : String(reason));
    }).finally(() => { if (!cancelled) setLoading(false); });
    return () => { cancelled = true; };
  }, [projectPath]);

  useEffect(() => {
    const needle = query.trim().toLocaleLowerCase();
    if (!needle || !projectPath) {
      searchGeneration.current += 1;
      setSearching(false);
      return;
    }
    const generation = ++searchGeneration.current;
    let cancelled = false;
    setSearching(true);
    setSearchEntries({});
    setError("");

    void (async () => {
      const visited = new Set<string>();
      const pending = [""];
      while (pending.length > 0 && !cancelled && generation === searchGeneration.current && visited.size < 2000) {
        const directory = pending.shift()!;
        if (visited.has(directory)) continue;
        visited.add(directory);
        const entries = await window.crimson.projectFiles.list(directory || undefined);
        if (cancelled || generation !== searchGeneration.current) return;
        const matching = entries.filter(entry => entry.name.toLocaleLowerCase().includes(needle));
        setSearchEntries(previous => ({ ...previous, [directory]: entries }));
        for (const entry of entries) if (entry.kind === "directory") pending.push(entry.relativePath);
        // If a folder name matches, include its descendants in the rendered search results too.
        if (matching.some(entry => entry.kind === "directory")) {
          // Descendant directories are already queued and will populate as the scan continues.
        }
      }
    })().catch(reason => {
      if (!cancelled && generation === searchGeneration.current) setError(reason instanceof Error ? reason.message : String(reason));
    }).finally(() => {
      if (!cancelled && generation === searchGeneration.current) setSearching(false);
    });
    return () => { cancelled = true; };
  }, [projectPath, query, refreshTick]);

  const refresh = async () => {
    if (!projectPath) return;
    setLoading(true);
    setError("");
    try {
      const directories = new Set(["", ...Array.from(expanded).filter(Boolean)]);
      const results = await Promise.all(Array.from(directories, async directory => [directory, await window.crimson.projectFiles.list(directory || undefined)] as const));
      setEntriesByDirectory(Object.fromEntries(results));
      searchGeneration.current += 1;
      if (query.trim()) setRefreshTick(value => value + 1);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally { setLoading(false); }
  };

  const source = query.trim() ? searchEntries : entriesByDirectory;
  const matchingDirectoryPaths = useMemo(() => {
    if (!query.trim()) return new Set<string>();
    const matching = new Set<string>();
    for (const entries of Object.values(source)) {
      for (const entry of entries) {
        if (entry.name.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase())) {
          let parent = entry.relativePath.includes("/") ? entry.relativePath.slice(0, entry.relativePath.lastIndexOf("/")) : "";
          while (parent) {
            matching.add(parent);
            parent = parent.includes("/") ? parent.slice(0, parent.lastIndexOf("/")) : "";
          }
        }
      }
    }
    return matching;
  }, [query, source]);

  const toggleDirectory = async (entry: ProjectEntry) => {
    setExpanded(previous => {
      const next = new Set(previous);
      if (next.has(entry.relativePath)) next.delete(entry.relativePath);
      else next.add(entry.relativePath);
      return next;
    });
    if (!entriesByDirectory[entry.relativePath]) {
      try {
        const entries = await window.crimson.projectFiles.list(entry.relativePath);
        setEntriesByDirectory(previous => ({ ...previous, [entry.relativePath]: entries }));
      } catch (reason) { setError(reason instanceof Error ? reason.message : String(reason)); }
    }
  };

  const renderEntries = (directory: string, depth = 0): ReactNode => {
    const entries = source[directory] || [];
    const needle = query.trim().toLocaleLowerCase();
    const visible = entries.filter(entry => !needle || entry.name.toLocaleLowerCase().includes(needle) || matchingDirectoryPaths.has(entry.relativePath));
    return visible.map(entry => {
      if (entry.kind === "directory") {
        const isOpen = needle ? true : expanded.has(entry.relativePath);
        const hasChildren = Boolean(source[entry.relativePath]?.length);
        return <div key={entry.relativePath}>
          <button className="tree-item tree-file tree-entry tree-directory" style={{ paddingLeft: `${10 + depth * 14}px` }} aria-expanded={isOpen} onClick={() => void toggleDirectory(entry)}>
            {isOpen ? <ChevronDown size={13} /> : <ChevronRight size={13} />}{isOpen ? <FolderOpen size={14} /> : <Folder size={14} />}<span>{entry.name}</span>
          </button>
          {isOpen && hasChildren && renderEntries(entry.relativePath, depth + 1)}
          {isOpen && !hasChildren && loading && <div className="tree-loading" style={{ paddingLeft: `${34 + depth * 14}px` }}>Loading…</div>}
        </div>;
      }
      const pythonFile = entry.name.toLocaleLowerCase().endsWith(".py");
      const extension = entry.name.toLocaleLowerCase().match(/\.[^.]+$/)?.[0] || "";
      const cadFile = [".stl", ".obj", ".step", ".stp", ".iges", ".igs", ".gltf", ".glb", ".3mf", ".off", ".ply"].includes(extension);
      const textFile = [".txt", ".md", ".json", ".yaml", ".yml", ".toml", ".xml", ".csv", ".tsv", ".html", ".htm", ".css", ".js", ".jsx", ".ts", ".tsx", ".c", ".h", ".cpp", ".hpp", ".rs", ".go", ".sh", ".bash", ".sql", ".ini", ".cfg", ".log", ".py"].includes(extension);
      const selected = selectedFilePath === entry.relativePath;
      const FileIcon = pythonFile ? FileCode2 : FileText;
      const openFile = () => {
        if (cadFile) selectTool("cad");
        else if (textFile) onOpenFile(entry.relativePath);
      };
      const openHint = pythonFile ? "Double-click to open in Python IDE" : cadFile ? "Double-click to open in CAD Modeler" : textFile ? "Double-click to open in Text Editor" : entry.relativePath;
      return <button key={entry.relativePath} className={`tree-item tree-file tree-entry${selected ? " selected" : ""}`} style={{ paddingLeft: `${38 + depth * 14}px` }} aria-current={selected ? "true" : undefined} onClick={() => onSelectFile(entry.relativePath)} onDoubleClick={openFile} title={openHint}>
        <FileIcon size={14} /><span>{entry.name}</span>
      </button>;
    });
  };

  return <div className="project-panel">
    <div className="panel-overline">WORKSPACE</div>
    <div className="project-root"><FolderOpen size={15} /><span title={projectPath}>{rootName}</span><button className="project-refresh" title="Refresh project files" aria-label="Refresh project files" onClick={() => void refresh()} disabled={!projectPath || loading}><RefreshCw size={13} className={loading ? "is-spinning" : ""} /></button></div>
    <div className="tree-section-label">TOOLS</div>
    {TOOLS.map(tool => { const Icon = tool.icon; return <button className="tree-item" key={tool.id} onClick={() => selectTool(tool.id)}><Icon size={15} /><span>{tool.label}</span></button>; })}
    <div className="project-files-heading"><div className="tree-section-label tree-files-label">PROJECT FILES</div><span>{query.trim() && searching ? "Searching…" : ""}</span></div>
    <label className="project-filter"><Search size={13} /><input aria-label="Filter project files" value={query} onChange={event => setQuery(event.target.value)} placeholder="Filter files…" /><button type="button" aria-label="Clear file filter" title="Clear filter" onClick={() => setQuery("")} disabled={!query}><span>×</span></button></label>
    <div className="project-tree" role="tree" aria-label="Project files">
      {error && <div className="tree-error" role="alert"><AlertCircle size={13} /><span>{error}</span></div>}
      {loading && !entriesByDirectory[""] && <div className="tree-loading">Loading project files…</div>}
      {!loading && !error && !entriesByDirectory[""]?.length && !query.trim() && <div className="tree-empty">This project is empty.</div>}
      {query.trim() && !searching && !Object.values(searchEntries).some(entries => entries.some(entry => entry.name.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase()))) && <div className="tree-empty">No matching files or folders.</div>}
      {renderEntries("")}
    </div>
    <button className="open-project" onClick={onOpenProject}><FolderOpen size={14} /> Open project folder</button>
  </div>;
}
