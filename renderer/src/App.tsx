import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Actions, Layout, Model, TabNode, TabSetNode, type Action } from "flexlayout-react";
import { Command, FolderOpen, Maximize2, Minimize2, Play, Search, Settings2 } from "lucide-react";
import crimsonMark from "./assets/crimson-mark.svg";
import { loadLayout } from "./app/layout";
import { loadSettings, type Settings } from "./app/settings";
import { TOOLS, type ToolId } from "./app/tools";
import { ConsolePanel } from "./components/ConsolePanel";
import { InspectorPanel } from "./components/InspectorPanel";
import { ProjectPanel } from "./components/ProjectPanel";
import { SettingsDialog } from "./components/SettingsDialog";
import { TimelinePanel } from "./components/TimelinePanel";
import { TerminalPanel } from "./components/TerminalPanel";
import { CircuitPanel } from "./panels/CircuitPanel";
import { CadModelerPanel } from "./panels/CadModelerPanel";
import { PhysicsPanel } from "./panels/PhysicsPanel";
import { PlanningPanel } from "./panels/PlanningPanel";
import { ScriptPanel } from "./panels/ScriptPanel";
import { TextEditorPanel } from "./panels/TextEditorPanel";
import type { RunHandler } from "./types";

function App() {
  const [model] = useState(loadLayout);
  const [settings, setSettings] = useState(loadSettings);
  const [activeTool, setActiveTool] = useState<ToolId>(() => {
    const workspace = model.getNodeById("workspace-tabs") as TabSetNode | undefined;
    const selected = (workspace?.getSelectedNode() as TabNode | undefined)?.getComponent();
    return TOOLS.some(tool => tool.id === selected) ? selected as ToolId : "physics";
  });
  const [runs, setRuns] = useState<CrimsonRun[]>([]);
  const [consoleLines, setConsoleLines] = useState<string[]>(["Crimson workbench ready."]);
  const [projectPath, setProjectPath] = useState("");
  const [selectedFilePath, setSelectedFilePath] = useState<string | null>(null);
  const [openedScript, setOpenedScript] = useState<{ filePath: string; initialCode: string } | null>(null);
  const [openedTextFile, setOpenedTextFile] = useState<{ filePath: string; initialCode: string } | null>(null);
  const [commandOpen, setCommandOpen] = useState(false);
  const [commandQuery, setCommandQuery] = useState("");
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [fullscreen, setFullscreen] = useState(false);
  const runHandlers = useRef<Record<string, () => void>>({});

  const log = useCallback((text: string) => {
    setConsoleLines(lines => [...lines.slice(-299), text]);
  }, []);

  const runEngine = useCallback<RunHandler>(async request => {
    log(`Running ${request.tool}…`);
    try {
      const result = await window.crimson.run(request);
      if (!result.ok) throw new Error(result.error || "engine run failed");
      setRuns(previous => [result, ...previous].slice(0, 20));
      log(`✓ ${result.title} · ${result.run_id}`);
    } catch (error) {
      log(`✕ ${error instanceof Error ? error.message : String(error)}`);
    }
  }, [log]);

  const registerRun = useCallback((tool: string, handler: () => void) => {
    runHandlers.current[tool] = handler;
  }, []);

  const selectTool = useCallback((tool: ToolId) => {
    setActiveTool(tool);
    model.doAction(Actions.selectTab(`tool-${tool}`));
  }, [model]);

  const openProject = useCallback(async () => {
    const path = await window.crimson.chooseProject();
    if (path) {
      setProjectPath(path);
      setSelectedFilePath(null);
      setOpenedScript(null);
      setOpenedTextFile(null);
      log(`Opened project ${path}`);
    }
  }, [log]);

  const openScriptFile = useCallback(async (filePath: string) => {
    try {
      const initialCode = await window.crimson.projectFiles.readText(filePath);
      setSelectedFilePath(filePath);
      setOpenedScript({ filePath, initialCode });
      selectTool("script");
    } catch (error) { log(`Could not open ${filePath}: ${error instanceof Error ? error.message : String(error)}`); }
  }, [log, selectTool]);

  const openTextFile = useCallback(async (filePath: string) => {
    try {
      const initialCode = await window.crimson.projectFiles.readText(filePath);
      setSelectedFilePath(filePath);
      setOpenedTextFile({ filePath, initialCode });
      selectTool("editor");
    } catch (error) { log(`Could not open ${filePath}: ${error instanceof Error ? error.message : String(error)}`); }
  }, [log, selectTool]);

  const openProjectFile = useCallback((filePath: string) => {
    if (filePath.toLocaleLowerCase().endsWith(".py")) void openScriptFile(filePath);
    else void openTextFile(filePath);
  }, [openScriptFile, openTextFile]);

  const factoryState = useRef({ activeTool, consoleLines, log, projectPath, selectedFilePath, openedScript, openedTextFile, openProject, openProjectFile, registerRun, runs, runEngine, selectTool });
  factoryState.current = { activeTool, consoleLines, log, projectPath, selectedFilePath, openedScript, openedTextFile, openProject, openProjectFile, registerRun, runs, runEngine, selectTool };

  const saveLayout = useCallback(() => {
    try { localStorage.setItem("crimson.layout.v2", JSON.stringify(model.toJson())); }
    catch { log("Could not save panel layout."); }
  }, [log, model]);

  useEffect(() => {
    const handleKeys = (event: KeyboardEvent) => {
      if ((event.ctrlKey || event.metaKey) && event.shiftKey && event.key.toLowerCase() === "p") {
        event.preventDefault(); setCommandOpen(true); setCommandQuery("");
      }
      if (event.key === "Escape") { setCommandOpen(false); setSettingsOpen(false); }
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === ",") {
        event.preventDefault(); setSettingsOpen(true);
      }
    };
    window.addEventListener("keydown", handleKeys);
    return () => window.removeEventListener("keydown", handleKeys);
  }, []);

  useEffect(() => {
    localStorage.setItem("crimson.settings", JSON.stringify(settings));
    document.documentElement.dataset.theme = settings.theme;
    document.documentElement.style.setProperty("--accent", settings.accent);
    document.documentElement.style.setProperty("--font-size", `${settings.fontSize}px`);
  }, [settings]);

  useEffect(() => {
    window.crimson.getProject().then(setProjectPath).catch(error => log(`Project lookup failed: ${String(error)}`));
  }, [log]);

  useEffect(() => window.crimson.onFullscreenChange(setFullscreen), []);

  const factory = useCallback((node: TabNode) => {
    const state = factoryState.current;
    const component = node.getComponent();
    if (component === "project") return <ProjectPanel projectPath={state.projectPath} selectTool={state.selectTool} onOpenProject={state.openProject} selectedFilePath={state.selectedFilePath} onSelectFile={setSelectedFilePath} onOpenFile={state.openProjectFile} />;
    if (component === "inspector") return <InspectorPanel tool={state.activeTool} />;
    if (component === "console") return <ConsolePanel lines={state.consoleLines} onClear={() => setConsoleLines([])} />;
    if (component === "terminal") return <TerminalPanel />;
    if (component === "timeline") return <TimelinePanel runs={state.runs} />;
    if (component === "script") return <ScriptPanel
      log={state.log}
      filePath={state.openedScript?.filePath}
      initialCode={state.openedScript?.initialCode ?? "import math\nprint('Hello from Crimson')\nprint(math.sqrt(144))"}
      onSave={async (filePath, contents) => {
        try {
          await window.crimson.projectFiles.writeText(filePath, contents);
          state.log(`Saved ${filePath}`);
        } catch (error) {
          state.log(`Could not save ${filePath}: ${error instanceof Error ? error.message : String(error)}`);
          throw error;
        }
      }}
    />;
    if (component === "editor") return <TextEditorPanel
      filePath={state.openedTextFile?.filePath}
      initialCode={state.openedTextFile?.initialCode ?? ""}
      onSave={async (filePath, contents) => {
        try {
          await window.crimson.projectFiles.writeText(filePath, contents);
          state.log(`Saved ${filePath}`);
        } catch (error) {
          state.log(`Could not save ${filePath}: ${error instanceof Error ? error.message : String(error)}`);
          throw error;
        }
      }}
    />;
    if (component === "physics") return <PhysicsPanel runEngine={state.runEngine} registerRun={state.registerRun} />;
    if (component === "circuit") return <CircuitPanel runEngine={state.runEngine} registerRun={state.registerRun} />;
    if (component === "cad") return <CadModelerPanel projectPath={state.projectPath} />;
    if (component === "planning") return <PlanningPanel />;
    return <div className="empty-panel">Unknown panel</div>;
  }, []);

  const handleLayoutAction = useCallback((action: Action) => {
    if (action.type === Actions.SELECT_TAB) {
      const selected = model.getNodeById(String(action.data.tabNodeId)) as TabNode | undefined;
      const component = selected?.getComponent();
      if (component && TOOLS.some(tool => tool.id === component)) setActiveTool(component as ToolId);
    }
    return action;
  }, [model]);

  const commands = useMemo(() => [
    ...TOOLS.map(tool => ({ title: `Open ${tool.label}`, run: () => selectTool(tool.id) })),
    { title: "Run active tool", run: () => runHandlers.current[activeTool]?.() },
    { title: "Open project…", run: openProject },
    { title: "Focus project tree", run: () => model.doAction(Actions.selectTab("project-panel")) },
    { title: "Toggle fullscreen", run: async () => setFullscreen(await window.crimson.toggleFullscreen()) },
    { title: "Open settings", run: () => setSettingsOpen(true) },
  ], [activeTool, model, openProject, selectTool]);
  const visibleCommands = commands.filter(item => item.title.toLowerCase().includes(commandQuery.toLowerCase()));

  const runCommand = (command: typeof commands[number]) => {
    setCommandOpen(false);
    command.run();
  };

  return (
    <div className="app-shell">
      <header className="topbar">
        <div className="brand"><img src={crimsonMark} alt="Crimson" /></div>
        <div className="project-chip"><FolderOpen size={14} />{projectPath.split(/[\\/]/).pop()}</div>
        <div className="topbar-spacer" />
        <button className="command-trigger" onClick={() => { setCommandOpen(true); setCommandQuery(""); }}>
          <Command size={14} /><span>Command palette</span><kbd>⌃⇧P</kbd>
        </button>
        <div className="toolbar-divider" />
        <button className="toolbar-run" onClick={() => runHandlers.current[activeTool]?.()}><Play size={14} fill="currentColor" /> Run</button>
        <button className="icon-button" title={fullscreen ? "Exit fullscreen (Esc)" : "Enter fullscreen (F11)"} onClick={async () => setFullscreen(await window.crimson.toggleFullscreen())}>{fullscreen ? <Minimize2 size={16} /> : <Maximize2 size={16} />}</button>
        <button className="icon-button" title="Settings" onClick={() => setSettingsOpen(true)}><Settings2 size={17} /></button>
      </header>
      <main className={`dock-host flexlayout__theme_dark ${settings.theme === "light" ? "theme-light" : ""}`}>
        <Layout
          model={model}
          factory={factory}
          onModelChange={saveLayout}
          onAction={handleLayoutAction}
        />
      </main>

      {commandOpen && <div className="modal-scrim" onMouseDown={event => { if (event.target === event.currentTarget) setCommandOpen(false); }}>
        <div className="command-modal">
          <div className="command-input-wrap"><Search size={17} /><input autoFocus value={commandQuery} onChange={event => setCommandQuery(event.target.value)} placeholder="Type a command or tool name…" onKeyDown={event => { if (event.key === "Enter" && visibleCommands[0]) runCommand(visibleCommands[0]); }} /><kbd>ESC</kbd></div>
          <div className="command-list">{visibleCommands.map(command => <button key={command.title} onClick={() => runCommand(command)}>{command.title}<span>↵</span></button>)}</div>
        </div>
      </div>}
    {settingsOpen && <SettingsDialog settings={settings} onChange={setSettings} onClose={() => setSettingsOpen(false)} onResetLayout={() => { localStorage.removeItem("crimson.layout.v2"); window.location.reload(); }} />}
    </div>
  );
}

export default App;
