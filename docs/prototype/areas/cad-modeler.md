# CAD Modeler

CAD Modeler is a small, embedded solid-modeling workspace for box and cylinder primitives. It uses `@jscad/modeling` as a JavaScript CSG geometry kernel; Three.js is only the interactive WebGL viewport, picking, and camera controls. The editable model stores primitive parameters, not viewport meshes. Editing dimensions or transforms regenerates each JSCAD solid.

## Model and controls

Model JSON has `schemaVersion: 1`, explicit `units: "mm"`, and a `parts` array. A box stores width/depth/height in mm; a cylinder stores diameter/height in mm. Each part also stores an XYZ position in mm and XYZ Euler rotation in degrees. Camera orbit, target, and zoom are transient viewport state and are never written into the model.

Add a box or cylinder from the parts tree, select it in the tree or by clicking its solid, then edit its exact dimensions, name, position, or rotation in the inspector. Delete removes the selected solid. In the viewport, left-drag orbits, right-drag pans, the wheel zooms, and clicking empty space clears selection. The model is limited to 100 primitives; dimensions must be finite and between 0.1 and 100,000 mm, and translations are bounded to ±1,000,000 mm.

Save and open use `window.crimson.projectFiles` for the currently selected project: `list("cad")`, `readText("cad/<name>.json")`, and `writeText("cad/<name>.json", text)`. The project-file service creates missing parent directories for writes. JSON is validated before it replaces the current model or is saved.

Export STL produces a triangulated mesh in the model's millimetre coordinate scale. STL itself does not encode units or editable feature history, so downstream software must interpret coordinates as mm. Cylinders are polygonal CSG solids (48 radial segments), as expected for STL mesh exchange.

## Scope and dependencies

This is a bounded primitive-solid editor, not a full mechanical CAD system. It does not yet provide sketches, constraints, Boolean feature history, fillets, assemblies, STEP/B-rep export, or arbitrary surface modeling. The current JSCAD solids are real kernel geometry derived from editable primitive parameters, but there is no general-purpose OpenCascade/STEP kernel.

The embedded CAD dependencies are `@jscad/modeling` 2.13.0 (CSG solids), `three` 0.170.0 (viewport and ray picking), and `@types/three` 0.170.0 (development types). The stack has no React peer dependency and is used with this app's React 18 renderer. A focused module bundle and CAD model/geometry tests verify the integration.
