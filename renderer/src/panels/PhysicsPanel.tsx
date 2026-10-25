import { useCallback, useEffect, useRef, useState } from "react";
import { Atom, Play, Plus, Trash2 } from "lucide-react";
import { NumericField } from "../components/NumericField";
import type { RunHandler } from "../types";
import { PhysicsScene } from "./physics/PhysicsScene";
import { createBody, type ForceInput, type RigidBody } from "./physics/types";

type MechanicsField = Exclude<keyof RigidBody, "id" | "name" | "forces">;

export function PhysicsPanel({ runEngine, registerRun }: { runEngine: RunHandler; registerRun: (tool: string, handler: () => void) => void }) {
  const [mode, setMode] = useState<"projectile" | "mechanics">("projectile");
  const [speed, setSpeed] = useState(30);
  const [angle, setAngle] = useState(45);
  const [projectileGravity, setProjectileGravity] = useState(9.81);
  const [duration, setDuration] = useState(5);
  const [cadence, setCadence] = useState(0.05);
  const [bodies, setBodies] = useState<RigidBody[]>([createBody(1)]);
  const [selectedId, setSelectedId] = useState("body-1");
  const [feedback, setFeedback] = useState<{ kind: "info" | "error"; message: string } | null>(null);
  const [lastRun, setLastRun] = useState<string | null>(null);
  const nextBodyNumber = useRef(2);
  const selectedBody = bodies.find(body => body.id === selectedId) ?? bodies[0];

  const updateBody = (id: string, update: Partial<RigidBody>) => {
    setBodies(current => current.map(body => body.id === id ? { ...body, ...update } : body));
  };
  const updateSelected = (field: MechanicsField, value: number) => {
    if (selectedBody) updateBody(selectedBody.id, { [field]: value });
  };
  const updateForce = (index: number, field: keyof ForceInput, value: number) => {
    if (!selectedBody) return;
    const forces = selectedBody.forces.map((force, forceIndex) => forceIndex === index ? { ...force, [field]: value } : force);
    updateBody(selectedBody.id, { forces });
  };
  const addBody = () => {
    const body = createBody(nextBodyNumber.current++);
    setBodies(current => [...current, body]);
    setSelectedId(body.id);
    setFeedback({ kind: "info", message: `${body.name} added. Drag it in the scene or edit its initial conditions.` });
  };
  const removeSelected = () => {
    if (!selectedBody || bodies.length <= 1) return;
    const remaining = bodies.filter(body => body.id !== selectedBody.id);
    setBodies(remaining);
    setSelectedId(remaining[0].id);
  };

  const execute = useCallback(() => {
    if (mode === "projectile") {
      if (!Number.isFinite(speed) || speed <= 0) {
        setFeedback({ kind: "error", message: "Error: launch speed must be a positive finite number." });
        return;
      }
      if (!Number.isFinite(angle)) {
        setFeedback({ kind: "error", message: "Error: launch angle must be finite." });
        return;
      }
      if (!Number.isFinite(projectileGravity) || projectileGravity <= 0) {
        setFeedback({ kind: "error", message: "Error: gravity must be a positive finite number." });
        return;
      }
      const params = { speed, angle, gravity: projectileGravity, duration: 10, dt: 0.02 };
      setLastRun(`${speed} m/s at ${angle}° · g = ${projectileGravity} m/s²`);
      setFeedback({ kind: "info", message: "Python/SciPy projectile run submitted. Check Console and Plot / Signal for results." });
      void runEngine({ tool: "physics2d", params }).catch(error => {
        setFeedback({ kind: "error", message: `Error: run failed: ${error instanceof Error ? error.message : String(error)}` });
      });
      return;
    }

    const finiteValues = Number.isFinite(duration) && Number.isFinite(cadence)
      && bodies.every(body => Object.values(body).filter(value => typeof value === "number").every(Number.isFinite)
        && body.forces.every(force => Object.values(force).every(Number.isFinite)));
    if (!finiteValues) {
      setFeedback({ kind: "error", message: "Error: mechanics inputs and force values must all be finite." });
      return;
    }
    if (bodies.some(body => body.mass <= 0 || body.inertia <= 0)) {
      setFeedback({ kind: "error", message: "Error: every body's mass and moment of inertia must be positive." });
      return;
    }
    if (duration <= 0 || cadence <= 0 || bodies.some(body => body.gravity < 0)) {
      setFeedback({ kind: "error", message: "Error: duration and output cadence must be positive; gravity cannot be negative." });
      return;
    }
    const params = {
      duration,
      dt: cadence,
      bodies: bodies.map(({ id: _id, ...body }) => body),
    };
    setLastRun(`${bodies.length} free rigid bod${bodies.length === 1 ? "y" : "ies"} · ${duration} s`);
    setFeedback({ kind: "info", message: "Python/SciPy mechanics run submitted. Bodies move independently; no contact or collisions are modeled." });
    void runEngine({ tool: "mechanics", params }).catch(error => {
      setFeedback({ kind: "error", message: `Error: run failed: ${error instanceof Error ? error.message : String(error)}` });
    });
  }, [angle, bodies, cadence, duration, mode, projectileGravity, runEngine, speed]);

  useEffect(() => registerRun("physics", execute), [execute, registerRun]);

  return <div className="tool-page">
    <div className="tool-heading">
      <div><div className="eyebrow">MECHANICS</div><h1>2D Physics Lab</h1><p>Edit scene bodies, then solve projectile motion or planar free-body motion with SciPy.</p></div>
      <button className="primary-button" onClick={execute}><Play size={14} />Run simulation</button>
    </div>
    <div className="tool-body-grid">
      <div className="canvas-card">
        <div className="card-title"><Atom size={16} />{mode === "projectile" ? "Projectile preview" : "Editable mechanics scene"}<span className="pill">2D</span></div>
        {mode === "projectile"
          ? <div className="physics-preview"><div className="ground-line" /><div className="trajectory-curve" /><div className="launch-point" /><span className="axis-label axis-x">x (m)</span><span className="axis-label axis-y">y (m)</span></div>
          : <>
            <div style={{ display: "flex", gap: 7, alignItems: "center", flexWrap: "wrap", marginTop: 14 }}>
              <button className="secondary-button" disabled={bodies.length >= 32} type="button" onClick={addBody}><Plus size={13} />Add body</button>
              {bodies.map(body => <button
                aria-pressed={body.id === selectedId}
                className={`secondary-button${body.id === selectedId ? " selected" : ""}`}
                key={body.id}
                onClick={() => setSelectedId(body.id)}
                style={body.id === selectedId ? { borderColor: "var(--accent)", color: "var(--text)" } : undefined}
                type="button"
              >{body.name}</button>)}
              <button aria-label={`Remove ${selectedBody?.name ?? "selected body"}`} className="icon-button" disabled={bodies.length <= 1} onClick={removeSelected} type="button"><Trash2 size={13} /></button>
            </div>
            <div className="physics-preview" style={{ height: 325, marginTop: 12, background: "transparent" }}>
              <PhysicsScene
                bodies={bodies}
                onMove={(id, x, y) => updateBody(id, { x, y })}
                onRotate={(id, theta) => updateBody(id, { theta })}
                onSelect={setSelectedId}
                selectedId={selectedId}
              />
            </div>
            <div className="subsystem-note" style={{ marginTop: 10 }}>
              {bodies.length} independently simulated body{bodies.length === 1 ? "" : "ies"}. Drag or edit x/y and θ to set solver initial conditions; contact and collisions are not modeled.
            </div>
          </>}
      </div>
      <div className="control-card">
        <label className="numeric-field"><span>Simulation model</span><div><select aria-label="Simulation model" value={mode} onChange={event => setMode(event.target.value as "projectile" | "mechanics")} style={{ width: "100%", padding: "0 9px", border: 0, color: "var(--text)", background: "var(--surface-2)" }}><option value="projectile">Projectile (Python / SciPy)</option><option value="mechanics">Free rigid bodies (Python / SciPy)</option></select></div></label>
        {mode === "projectile" ? <>
          <div className="card-title">INITIAL CONDITIONS</div>
          <NumericField label="Launch speed" unit="m/s" value={speed} onChange={setSpeed} />
          <NumericField label="Launch angle" unit="deg" value={angle} onChange={setAngle} />
          <NumericField label="Gravity" unit="m/s²" value={projectileGravity} onChange={setProjectileGravity} />
          <div className="subsystem-note">Legacy projectile outputs and units are retained. The Python solver uses SciPy solve_ivp with a 10 s duration and 0.02 s output cadence.</div>
        </> : selectedBody && <>
          <div className="card-title">{selectedBody.name.toUpperCase()} · INITIAL STATE</div>
          <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr" }}>
            <NumericField label="Initial x" unit="m" value={selectedBody.x} onChange={value => updateSelected("x", value)} />
            <NumericField label="Initial y" unit="m" value={selectedBody.y} onChange={value => updateSelected("y", value)} />
            <NumericField label="Orientation θ" unit="rad" value={selectedBody.theta} onChange={value => updateSelected("theta", value)} />
            <NumericField label="Initial ω" unit="rad/s" value={selectedBody.omega} onChange={value => updateSelected("omega", value)} />
            <NumericField label="Initial vx" unit="m/s" value={selectedBody.vx} onChange={value => updateSelected("vx", value)} />
            <NumericField label="Initial vy" unit="m/s" value={selectedBody.vy} onChange={value => updateSelected("vy", value)} />
          </div>
          <div className="card-title">BODY PROPERTIES & ENVIRONMENT</div>
          <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr" }}>
            <NumericField label="Mass" unit="kg" value={selectedBody.mass} onChange={value => updateSelected("mass", value)} />
            <NumericField label="Moment of inertia" unit="kg·m²" value={selectedBody.inertia} onChange={value => updateSelected("inertia", value)} />
            <NumericField label="Gravity" unit="m/s²" value={selectedBody.gravity} onChange={value => updateSelected("gravity", value)} />
            <NumericField label="Pure torque" unit="N·m" value={selectedBody.torque} onChange={value => updateSelected("torque", value)} />
          </div>
          <div className="card-title" style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}><span>CONSTANT FORCES</span><button className="secondary-button" type="button" onClick={() => updateBody(selectedBody.id, { forces: [...selectedBody.forces, { fx: 0, fy: 0, point_x: 0, point_y: 0 }] })}><Plus size={13} />Add force</button></div>
          {selectedBody.forces.map((force, index) => <fieldset key={index} style={{ border: "1px solid var(--border)", borderRadius: 5, margin: "10px 0", padding: "4px 10px 8px" }}>
            <legend style={{ color: "var(--muted)", fontSize: 10 }}>Force {index + 1} <button aria-label={`Remove force ${index + 1}`} className="icon-button" type="button" onClick={() => updateBody(selectedBody.id, { forces: selectedBody.forces.filter((_, forceIndex) => forceIndex !== index) })}><Trash2 size={12} /></button></legend>
            <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr" }}>
              <NumericField label="World force Fx" unit="N" value={force.fx} onChange={value => updateForce(index, "fx", value)} />
              <NumericField label="World force Fy" unit="N" value={force.fy} onChange={value => updateForce(index, "fy", value)} />
              <NumericField label="Body point x" unit="m" value={force.point_x} onChange={value => updateForce(index, "point_x", value)} />
              <NumericField label="Body point y" unit="m" value={force.point_y} onChange={value => updateForce(index, "point_y", value)} />
            </div>
          </fieldset>)}
          <div className="card-title">OUTPUT</div>
          <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr" }}>
            <NumericField label="Duration" unit="s" value={duration} onChange={setDuration} />
            <NumericField label="Output cadence" unit="s" value={cadence} onChange={setCadence} />
          </div>
          <div className="subsystem-note">Each body has its own mass, inertia, initial conditions, applied forces/torque, and gravity. SciPy solve_ivp runs in a dedicated process (not the mutable Script IDE kernel). Install it locally with <code>./kernels/setup-mechanics.sh</code>.</div>
        </>}
        {lastRun && <div className="subsystem-note">Last submitted run: {lastRun}</div>}
        {feedback && <div className="subsystem-note" role={feedback.kind === "error" ? "alert" : "status"}>{feedback.message}</div>}
      </div>
    </div>
  </div>;
}
