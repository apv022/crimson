export function ConsolePanel({ lines, onClear }: { lines: string[]; onClear: () => void }) {
  return <div className="console-panel">
    <div className="bottom-toolbar"><span>RUN CONSOLE</span><div className="topbar-spacer" /><button className="text-button" onClick={onClear}>Clear</button></div>
    <div className="console-lines">{lines.map((line, i) => <div className="console-line" key={`${i}-${line}`}><span className="console-prompt">›</span>{line}</div>)}</div>
  </div>;
}
