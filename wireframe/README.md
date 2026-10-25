# Crimson wireframe set

All design files use the local Wireframe JSON contract and are stored directly
in this project's registered folder (`/app/crimson/wireframe`). Read
`AGENTS.md`/`wirespec.md` in `/app/wireframe` for schema and output rules.

| File | Level | Contents | Current status |
|---|---|---|---|
| `crimson-overview.json` | A | Workflow inputs, core, app areas, outputs. | Long-term map; prototype areas will be marked implemented/partial and others roadmap. |
| `crimson-shared-shell.json` | C | Project, workspace, inspector, console/timeline, command/settings shell. | Must match actual Electron/FlexLayout code. |
| `crimson-app-script-ide.json` | B | CodeMirror → persistent Python kernel → Console. | Implemented prototype. |
| `crimson-app-physics2d.json` | B | Projectile and editable planar-body scene → dedicated Python/SciPy solver → signals/run artifact. | Bodies are independent; no contact or collision model. |
| `crimson-app-circuit-studio.json` | B | RLC parameter form → series RLC solver → signals. | Static schematic plus RLC solver. |
| `crimson-app-plot-viewer.json` | B | Latest-run signals → ECharts. | No CSV/overlay/export yet. |
| `crimson-app-experiment-lab.json` | B | Launch-speed grid → apogee criterion → signals. | No random Monte Carlo. |
| `crimson-app-planning-canvas.json` | B | Overview JSON → graph → selected note. | Read-only map. |
| `crimson-codebase-map.json` | D | Source modules, functions, process and data-flow references. | Code-level index; complements `docs/CODEMAP.md`. |

Notes follow `TYPE: Title` then `Status:`, `In:`, `Out:`, `Uses:`, `See:` as
relevant. Links mean data/control flow and must connect existing box IDs. The
plan's future tools remain visible in Level A but are explicitly labeled
roadmap rather than silently presented as implemented.
