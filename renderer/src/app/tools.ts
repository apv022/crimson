import { Atom, Box, CircuitBoard, Code2, Layers3, TerminalSquare, type LucideIcon } from "lucide-react";

export const TOOLS = [
  { id: "script", label: "Python IDE", icon: TerminalSquare, hint: "Write and run Python" },
  { id: "editor", label: "Text Editor", icon: Code2, hint: "Edit project files" },
  { id: "cad", label: "CAD Modeler", icon: Box, hint: "Create and inspect 3D models" },
  { id: "physics", label: "2D Physics", icon: Atom, hint: "Newtonian simulation" },
  { id: "circuit", label: "Circuit Studio", icon: CircuitBoard, hint: "RLC schematic and transient" },
  { id: "planning", label: "Planning Canvas", icon: Layers3, hint: "Workflow map and app designs" },
] as const satisfies ReadonlyArray<{ id: string; label: string; icon: LucideIcon; hint: string }>;

export type ToolId = (typeof TOOLS)[number]["id"];
