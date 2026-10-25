# Planar free rigid-body mechanics

`mechanics` is a deliberately small first slice of classical mechanics: one or
more independent free planar rigid bodies, each with two translational and one
rotational coordinate. Bodies do not interact. There are no joints, constraints,
collisions/contact, articulated bodies, or deformable objects. The legacy
`physics2d` projectile mode is available in the same panel and also uses this
Python/SciPy solver.

## Request and equations

The request uses `{tool: "mechanics", params}`. For compatibility, `params`
accepts the original flat one-body form: `x`, `y`, `theta`, `vx`, `vy`, and
`omega` (default zero); positive `mass` (kg), positive `inertia` (kg·m²),
non-negative `gravity` (m/s², default 9.81), optional pure `torque` (N·m,
default zero), `forces` (default empty array), positive `duration` (s), and
positive `dt` output cadence (s). A scene request instead supplies a `bodies`
array of body objects with those state/property fields and an optional `name`;
`duration` and `dt` remain shared. The UI sends each editable scene body in this
array. A force is
`{fx, fy, point_x, point_y}`: `fx` and `fy` are constant world-frame force
components in newtons; the point coordinates are a lever arm in body-frame
meters relative to the center of mass.

For each state `[x, y, θ, vx, vy, ω]`, the solver integrates `xdot=vx`,
`ydot=vy`, `θdot=ω`, `vdot=ΣF/m + [0, -g]`, and `ωdot=Στ/I`. For each force
it rotates the body-frame lever arm by θ into world coordinates before applying
`τ = rx·Fy − ry·Fx`; the pure torque is added directly. Each body has its own
initial state, mass, inertia, gravity, force list, and pure torque. SI units are
used.

The dedicated `kernels/mechanics_solver.py` process handles one newline-delimited
JSON request and exits; it is separate from the persistent Script IDE kernel.
Integration is provided by SciPy `solve_ivp` (DOP853), not a Crimson-written
integrator. Output is sampled at `dt` cadence, starts at zero, includes the
exact requested final duration, and is capped at 100,000 intervals. A one-body
result preserves the six existing signal labels and units: `x position` (m),
`y position` (m), `orientation` (rad), `x velocity` (m/s), `y velocity` (m/s),
and `angular velocity` (rad/s). Multi-body runs include the body name in each
signal label; all series retain the normalized `time[]`, `values[]`, `label`,
and `unit` contract. Successful results are persisted under
`runs/<run_id>/run.json` by the normal run service.

## Python runtime setup

Run `./kernels/setup-mechanics.sh` from any directory to create the Crimson
repository's `.venv` and install only `kernels/mechanics-requirements.txt`
there. It does not install Python packages globally. The run service prefers
`CRIMSON_PYTHON`, then a `.venv` under the selected project, then the
repository-local `.venv`, and finally `python3` (`python` on Windows). If SciPy
is missing, the run error points to setup or an interpreter with SciPy. The
setup script uses `CRIMSON_PYTHON` (or `python3`) to create the environment.
The Electron run service routes both `physics2d` and `mechanics` through this
dedicated solver process; it does not launch a C++ engine.

## Extension point

Keep this free-body model separate from constrained or articulated dynamics.
When joints, constraints, or contact become requirements, extend the adapter
boundary with an established mechanics engine rather than expanding this solver
into a general physics library.
