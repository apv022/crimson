---
name: physics-simulation
description: Simulate mechanics and heat conduction with Crimson and check the result against exact solutions. Use for masses, springs and dampers, resonance and natural frequencies, projectiles with drag, pendulums at any amplitude, double pendulums and rod linkages, planar rigid bodies, spinning or tumbling bodies in space, and steady or transient heat conduction in a slab or rectangle. Not for contact, collisions, robots with motors and controllers (use robotics-simulation), stress analysis or fluid flow.
---

# Physics simulation

All operations are safe: they take numbers with units, never code, so an agent
can run them without approval.

## Pick an operation

| Question | Operation |
| --- | --- |
| Vibration, damping, resonance, suspension | `physics.mass-spring` |
| Launch and flight | `physics.projectile` |
| Swing period | `physics.pendulum` |
| Double pendulum, chain, four-bar, rod force | `physics.linkage` |
| Free bodies in a plane with forces and torques | `physics.planar-bodies` |
| Spin, precession, tumbling | `physics.rotation-3d` |
| Heat through a wall | `physics.heat-1d` |
| Heat in a plate | `physics.heat-2d` |

`sol do crimson.capability --operation physics.pendulum --json` gives the input schema and the metrics.

## Run

Commands are Sol actions. The MCP tool `crimson_ACTION` and `crimson do ACTION --json JSON`
take the same JSON.

```sh
sol do crimson.run --json --args '{"project": "Bench", "operation": "physics.pendulum", "wait": 50,
  "params": {"angle": "90 deg", "duration": "60 s"}}'
```

Expect `period` 2.367842 s and `period_error` below 1e-6.

A linkage. Rod lengths are the start distances:

```sh
sol do crimson.run --json --args '{"project": "Bench", "operation": "physics.linkage", "wait": 50, "params": {
  "points": [{"name": "p", "fixed": true, "x": 0, "y": 0}, {"name": "bob", "mass": "2 kg", "x": 1, "y": 0}],
  "rods": [{"a": "p", "b": "bob"}], "duration": "2 s", "dt": "1 ms"}}'
```

Expect `max_force_p_bob` 58.86 N, which is 3 m g.

Edges of heat problems are objects: `{"type":"temperature","temperature":"100 degC"}`,
`{"type":"convection","temperature":"20 degC","h":25}` or
`{"type":"flux","flux":"500 W/m^2"}` (into the body). An edge left out is insulated.

Keep a run worth repeating as a study (`save_study`) with `checks` that name
where each value comes from. For a parameter study add a `sweep`; the path of a
list item uses its name: `springs[suspension].c`, `drive.frequency`, `angle`.

## Outputs

Metrics, plots, an animation for the mechanics operations, a field for
`heat-2d`, and a CSV of the samples.

## Before trusting a result

- Mechanics: `energy_balance_error` or `energy_drift` should be below about
  1e-6; `constraint_error` in a linkage too.
- `heat-1d`: compare `relative_error`, then sweep `cells` with
  `"convergence": {"metric": "probe_temperature", "size": "n"}`; the order is 2.
- `heat-2d`: `heat_balance_error` near zero shows the equations were solved, not
  that the grid is fine enough. Double `nx` and `ny` and compare.
- `mass-spring`: run again with `"solver": "scipy"` for an independent answer.

## Known answers

| Case | Expected |
| --- | --- |
| m = 1 kg, k = 40 N/m, c = 2 N*s/m | `frequency_1` 1.006584 Hz, `damping_ratio` 0.158114 |
| the same, 5 N at 0.981097 Hz for 20 s | `amplitude_mass` 0.400320 m |
| `examples/heat-conduction` study nafems-t4 | `probe_temperature` 18.25 degC within 1 % |

## Limits

No contact, collisions or joint friction; the skill `robotics-simulation` has them. A double pendulum is chaotic: trust
its energy and the first seconds, not its position after a long time. Heat
properties are constant. Displacements in `mass-spring` are measured from
equilibrium, so weight does not appear.

## When it fails

| Message | Do |
| --- | --- |
| Python ... is not available | the owner installs NumPy and SciPy (the `tools` action says how); `mass-spring` works without them |
| over the limit of 100000 samples | raise `dt`; it sets the output spacing only |
| initial velocities would stretch rod | give both ends velocities at right angles to the rod |
| steady temperature is not defined | fix a temperature or use convection on one edge, or set `"mode": "transient"` |
| too stiff for the built-in solver | use `"solver": "scipy"`, shorten the duration or drop very stiff parts |
