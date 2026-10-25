import { Layers3 } from "lucide-react";
import { TOOLS, type ToolId } from "../app/tools";

export function InspectorPanel({ tool }: { tool: ToolId }) {
  const info = TOOLS.find(item => item.id === tool) ?? TOOLS[0];
  return <div className="inspector-panel">
    <div className="panel-overline">ACTIVE TOOL</div>
    <div className="inspector-title">{info.label}</div>
    <p className="muted">{info.hint}</p>
    <div className="inspector-divider" />
    <div className="panel-overline">SELECTION</div>
    <div className="empty-selection"><Layers3 size={20} /><span>Select an object in the canvas to inspect its properties.</span></div>
    <div className="inspector-divider" />
    <div className="panel-overline">UNITS</div>
    <div className="unit-row"><span>Display system</span><span className="pill">SI</span></div>
    <div className="unit-row"><span>Internal values</span><span className="muted">SI base</span></div>
  </div>;
}
