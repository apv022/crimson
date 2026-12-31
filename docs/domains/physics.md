# Physics: mechanics and heat

Package `internal/adapters/physics`. Example projects: `examples/oscillator`,
`examples/heat-conduction`. Skill: `skills/physics-simulation`.

## Operations (all safe: they take numbers, never code)

| Operation | Model | Solver |
| --- | --- | --- |
| physics.mass-spring | up to 64 masses on a line, springs, dampers, one sinusoidal force; natural frequencies | built-in RK4, or SciPy DOP853 as an independent check |
| physics.projectile | point mass, optional quadratic drag, exact ground impact | SciPy DOP853 |
| physics.planar-bodies | up to 32 independent planar rigid bodies, constant forces at body points, torques | SciPy DOP853 |
| physics.pendulum | simple pendulum at any amplitude, viscous damping, exact period | SciPy DOP853 |
| physics.linkage | up to 40 point masses, 80 rigid rods: double pendulums, chains, four-bars; rod forces | SciPy DOP853 on the index-1 equations with Lagrange multipliers |
| physics.rotation-3d | Euler's equations with a quaternion attitude, body-fixed torque | SciPy DOP853 |
| physics.heat-1d | slab, steady or transient, analytical comparison built in | cell-centred finite volumes; sparse direct or Radau |
| physics.heat-2d | rectangle with one condition per edge, steady or transient | cell-centred finite volumes; sparse direct, Radau or BDF |

DOP853 runs at rtol 1e-10 and atol 1e-12. Heat transients run at rtol 1e-9
(1-D) and 1e-7 (2-D). Edge conditions are a temperature, a heat flux into the
body (0 = insulated) or convection.

Every mechanics run reports an energy balance; `linkage` also reports rod
length error, `rotation-3d` angular momentum drift. Look at these first.

## Not supported

Contact, collisions, friction, motors in joints, springs in `linkage`,
rigid 3-D mechanisms, position in `rotation-3d`, heat conduction in 3-D or in
shapes other than a slab and a rectangle, properties that depend on
temperature, radiation, phase change, contact resistance. MuJoCo was considered
for contact and 3-D mechanisms and is not integrated.

## Checked against

- Closed forms for the damped oscillator (all three regimes), the driven
  amplitude, a three-mass chain's frequencies, projectiles with and without
  drag, uniform acceleration and torque.
- The arithmetic-geometric mean for the pendulum period, 1 to 179 degrees.
- The two-angle double pendulum equations over 5 s; rod tension 3 m g.
- Precession of a symmetric body and Jacobi's solution for an asymmetric one.
- Series solutions for five sets of slab conditions and a square plate, the
  product solution for a transient bar, NAFEMS T4, observed order 2.

Tested with Python 3.12.3, NumPy 1.26.4 and SciPy 1.11.4 (both BSD-3-Clause)
on Ubuntu 24.04.

## Install

Ubuntu: `apt install python3-numpy python3-scipy`. Arch:
`pacman -S python-numpy python-scipy` (not tested here).

## Old files

`crimson do migrate` turns mass-spring `*.scene.json` files (with their sweep)
and the prototype's solver requests (`{"tool": "physics2d" | "mechanics" |
"experiment", "params": {...}}` in `scenes/` or `experiments/`) into studies.
One difference: a projectile now ends exactly at the ground, not at the first
sample below it.

## Upstream documentation

- https://docs.scipy.org/doc/scipy/reference/generated/scipy.integrate.solve_ivp.html
- https://docs.scipy.org/doc/scipy/reference/generated/scipy.special.ellipk.html (its argument is m = k^2)
