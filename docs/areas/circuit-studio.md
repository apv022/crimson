# Circuit Studio

Circuit Studio edits the supported ngspice subset (independent voltage sources, R, L, and C) on an `@xyflow/react` canvas. Click a palette button to add a part or drag it onto the canvas to place it; parts can be selected, moved, removed, and connected by dragging terminal handles. The canvas supports pan/zoom, wire deletion, a minimap, and selected-part/transient properties. Import accepts the existing `.cir` and JSON formats; export uses the existing save-circuit IPC.

`renderer/src/circuit.ts` remains the canonical `CircuitDesign` model. `panels/circuit/graph.ts` converts terminal node names to visual graph edges and back; positions and React Flow objects are never sent to the solver. Ground is an explicit canvas node and connections to it become terminal node name `0`. Removing wires splits terminal groups and allocates names for the newly separate nets. Run requests retain `{ tool: "circuit", params: { components, duration, timeStep } }` and continue through the existing ngspice service.

The editor supports two-terminal R/L/C/V components and does not model arbitrary SPICE devices, models, or subcircuits. Circuit conversion and panel interactions are covered by focused Vitest tests in `tests/circuit-graph.test.ts` and `tests/circuit-panel.test.tsx`.
