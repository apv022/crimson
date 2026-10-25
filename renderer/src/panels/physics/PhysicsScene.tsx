import { useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type PointerEvent as ReactPointerEvent } from "react";
import type { RigidBody } from "./types";

const WIDTH = 640;
const HEIGHT = 360;
const SCALE = 32;
const BODY_WIDTH = 54;
const BODY_HEIGHT = 34;

type DragState = { bodyId: string; mode: "move" | "rotate"; offsetX: number; offsetY: number } | null;

function toScene(x: number, y: number) {
  return { x: WIDTH / 2 + x * SCALE, y: HEIGHT / 2 - y * SCALE };
}

export function PhysicsScene({
  bodies,
  selectedId,
  onSelect,
  onMove,
  onRotate,
}: {
  bodies: RigidBody[];
  selectedId: string;
  onSelect: (id: string) => void;
  onMove: (id: string, x: number, y: number) => void;
  onRotate: (id: string, theta: number) => void;
}) {
  const drag = useRef<DragState>(null);
  const [dragging, setDragging] = useState(false);

  const scenePoint = (clientX: number, clientY: number, svg: SVGSVGElement) => {
    const bounds = svg.getBoundingClientRect();
    if (!bounds.width || !bounds.height) {
      return { x: (clientX - WIDTH / 2) / SCALE, y: (HEIGHT / 2 - clientY) / SCALE };
    }
    // SVG's default xMidYMid meet preserves its viewBox aspect ratio; account
    // for the centered letterbox so pointer coordinates match the visible grid.
    const scale = Math.min(bounds.width / WIDTH, bounds.height / HEIGHT);
    const offsetX = (bounds.width - WIDTH * scale) / 2;
    const offsetY = (bounds.height - HEIGHT * scale) / 2;
    const sceneX = (clientX - bounds.left - offsetX) / scale;
    const sceneY = (clientY - bounds.top - offsetY) / scale;
    return { x: (sceneX - WIDTH / 2) / SCALE, y: (HEIGHT / 2 - sceneY) / SCALE };
  };

  const beginDrag = (event: ReactPointerEvent<SVGElement>, bodyId: string, mode: "move" | "rotate") => {
    event.preventDefault();
    event.stopPropagation();
    onSelect(bodyId);
    const target = event.currentTarget as SVGElement & { setPointerCapture?: (pointerId: number) => void; ownerSVGElement: SVGSVGElement | null };
    const body = bodies.find(candidate => candidate.id === bodyId);
    const pointer = target.ownerSVGElement ? scenePoint(event.clientX, event.clientY, target.ownerSVGElement) : { x: 0, y: 0 };
    drag.current = {
      bodyId,
      mode,
      offsetX: mode === "move" && body ? body.x - pointer.x : 0,
      offsetY: mode === "move" && body ? body.y - pointer.y : 0,
    };
    setDragging(true);
    if (typeof target.setPointerCapture === "function") target.setPointerCapture(event.pointerId);
  };

  const movePointer = (event: ReactPointerEvent<SVGSVGElement>) => {
    if (!drag.current) return;
    const point = scenePoint(event.clientX, event.clientY, event.currentTarget);
    if (drag.current.mode === "move") {
      onMove(drag.current.bodyId, point.x + drag.current.offsetX, point.y + drag.current.offsetY);
      return;
    }
    const body = bodies.find(candidate => candidate.id === drag.current?.bodyId);
    if (body) onRotate(body.id, Math.atan2(point.y - body.y, point.x - body.x));
  };

  const endDrag = () => {
    drag.current = null;
    setDragging(false);
  };
  const selectOnKey = (event: ReactKeyboardEvent<SVGGElement>, bodyId: string) => {
    if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      onSelect(bodyId);
    }
  };

  return <div>
    <svg
      aria-label="Planar mechanics scene"
      className="physics-scene"
      onPointerMove={movePointer}
      onPointerUp={endDrag}
      onPointerCancel={endDrag}
      role="application"
      style={{ width: "100%", height: "325px", display: "block", touchAction: "none", cursor: dragging ? "grabbing" : "grab" }}
      viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
    >
      <defs>
        <marker id="physics-force-arrow" markerWidth="8" markerHeight="8" refX="6" refY="3" orient="auto" markerUnits="strokeWidth">
          <path d="M0,0 L0,6 L7,3 z" fill="#42d3bb" />
        </marker>
        <marker id="physics-body-arrow" markerWidth="8" markerHeight="8" refX="6" refY="3" orient="auto" markerUnits="strokeWidth">
          <path d="M0,0 L0,6 L7,3 z" fill="#ff8b93" />
        </marker>
        <marker id="physics-gravity-arrow" markerWidth="8" markerHeight="8" refX="6" refY="3" orient="auto" markerUnits="strokeWidth">
          <path d="M0,0 L0,6 L7,3 z" fill="#7b9cff" />
        </marker>
      </defs>
      <rect x="0" y="0" width={WIDTH} height={HEIGHT} rx="5" fill="#14171e" />
      {Array.from({ length: 19 }, (_, index) => <line key={`v${index}`} x1={index * 40} y1="0" x2={index * 40} y2={HEIGHT} stroke="#242832" strokeWidth="1" />)}
      {Array.from({ length: 11 }, (_, index) => <line key={`h${index}`} x1="0" y1={index * 36} x2={WIDTH} y2={index * 36} stroke="#242832" strokeWidth="1" />)}
      <line x1="18" y1={HEIGHT / 2} x2={WIDTH - 18} y2={HEIGHT / 2} stroke="#687184" strokeWidth="1.2" />
      <line x1={WIDTH / 2} y1="18" x2={WIDTH / 2} y2={HEIGHT - 18} stroke="#687184" strokeWidth="1.2" />
      <text x={WIDTH - 42} y={HEIGHT / 2 - 8} fill="#9ba3b2" fontSize="11">x (m)</text>
      <text x={WIDTH / 2 + 7} y="25" fill="#9ba3b2" fontSize="11">y (m)</text>

      {bodies.map(body => {
        const center = toScene(body.x, body.y);
        const selected = body.id === selectedId;
        const angleDegrees = -body.theta * 180 / Math.PI;
        const cosine = Math.cos(body.theta);
        const sine = Math.sin(body.theta);
        const handle = {
          x: center.x + Math.cos(body.theta) * 42,
          y: center.y - Math.sin(body.theta) * 42,
        };
        return <g key={body.id}>
          <g
            aria-label={`${body.name}, position ${body.x.toFixed(2)} m, ${body.y.toFixed(2)} m, orientation ${body.theta.toFixed(2)} rad`}
            data-testid={`physics-body-${body.id}`}
            onClick={() => onSelect(body.id)}
            onKeyDown={event => selectOnKey(event, body.id)}
            onPointerDown={event => beginDrag(event, body.id, "move")}
            role="button"
            style={{ cursor: selected ? "grabbing" : "grab", outline: "none" }}
            tabIndex={0}
            transform={`translate(${center.x} ${center.y}) rotate(${angleDegrees})`}
          >
            <rect
              x={-BODY_WIDTH / 2}
              y={-BODY_HEIGHT / 2}
              width={BODY_WIDTH}
              height={BODY_HEIGHT}
              rx="5"
              fill={selected ? "#30242d" : "#202631"}
              stroke={selected ? "#ff5262" : "#7b8799"}
              strokeWidth={selected ? 2.5 : 1.5}
            />
            <line x1="0" y1="0" x2={BODY_WIDTH / 2 - 5} y2="0" stroke="#ff8b93" strokeWidth="2" markerEnd="url(#physics-body-arrow)" />
            <circle cx="0" cy="0" r="3.5" fill="#f1f3f7" />
            <text x="0" y={-BODY_HEIGHT / 2 - 7} fill="#e5e8ee" fontSize="11" textAnchor="middle" transform={`rotate(${-angleDegrees})`}>{body.name}</text>
          </g>

          {body.forces.map((force, forceIndex) => {
            const start = toScene(
              body.x + cosine * force.point_x - sine * force.point_y,
              body.y + sine * force.point_x + cosine * force.point_y,
            );
            const magnitude = Math.hypot(force.fx, force.fy);
            if (magnitude === 0) return null;
            const arrowLength = Math.max(8, Math.min(42, magnitude * 2));
            const end = {
              x: start.x + force.fx / magnitude * arrowLength,
              y: start.y - force.fy / magnitude * arrowLength,
            };
            return <g key={`${body.id}-force-${forceIndex}`} pointerEvents="none">
              <line x1={start.x} y1={start.y} x2={end.x} y2={end.y} stroke="#42d3bb" strokeWidth="2" markerEnd="url(#physics-force-arrow)" />
              {selected && <text x={end.x + 4} y={end.y - 4} fill="#42d3bb" fontSize="9">F{forceIndex + 1}</text>}
            </g>;
          })}

          {body.gravity > 0 && <g pointerEvents="none">
            <line x1={center.x + 20} y1={center.y + 23} x2={center.x + 20} y2={center.y + 48} stroke="#7b9cff" strokeWidth="1.8" markerEnd="url(#physics-gravity-arrow)" />
            {selected && <text x={center.x + 25} y={center.y + 46} fill="#9eb4ff" fontSize="9">mg</text>}
          </g>}

          {selected && <g
            aria-label={`Rotate ${body.name}`}
            data-testid={`physics-rotation-handle-${body.id}`}
            onPointerDown={event => beginDrag(event, body.id, "rotate")}
            role="button"
            style={{ cursor: "crosshair" }}
          >
            <line x1={center.x + Math.cos(body.theta) * 27} y1={center.y - Math.sin(body.theta) * 27} x2={handle.x} y2={handle.y} stroke="#ff8b93" strokeDasharray="3 3" />
            <circle cx={handle.x} cy={handle.y} r="7" fill="#ff5262" stroke="#f7dadd" strokeWidth="1.5" />
            <text x={handle.x + 11} y={handle.y + 4} fill="#ffadb3" fontSize="9">θ</text>
          </g>}
          {selected && body.torque !== 0 && <text x={center.x - 32} y={center.y + 39} fill="#d3a8ff" fontSize="9">τ {body.torque.toFixed(2)} N·m</text>}
        </g>;
      })}
    </svg>
    <div className="physics-scene-caption" style={{ display: "flex", justifyContent: "space-between", gap: 10, marginTop: 8, color: "var(--muted)", fontSize: 10, flexWrap: "wrap" }}>
      <span>Drag a body to set x/y · drag its θ handle to set orientation</span>
      <span>Teal: applied force · blue: gravity · violet: torque</span>
    </div>
  </div>;
}
