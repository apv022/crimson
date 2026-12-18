# Projectile mode

The Physics panel keeps the legacy `physics2d` request and result contract, but
runs it through the dedicated Python/SciPy simulation process. Parameters are
`speed` (m/s), `angle` (degrees), `gravity` (m/s²), `duration` (s), and `dt`
(s). The normalized result retains `tool_id: "physics2d"`, metadata keys
`speed_m_s`, `angle_degrees`, and `apogee_m`, and the usual `signals` array.

SciPy `solve_ivp` (DOP853) integrates the point projectile under constant
downward gravity. The requested angle is converted from degrees to radians.
The constant-acceleration solution before ground impact is:

- `x(t) = speed · cos(angle) · t`
- `y(t) = speed · sin(angle) · t − gravity · t² / 2`
- `vx(t) = speed · cos(angle)`
- `vy(t) = speed · sin(angle) − gravity · t`

The four result signals remain `x position` (m), `y position` (m), `x velocity` (m/s), and `y velocity` (m/s), each sharing the sampled `time` array. Positive finite speed and gravity, a finite angle, and positive finite duration and `dt` are required. Runs are limited to 100,000 output intervals; duration need not be an exact multiple of `dt`, so the final interval ends exactly at the requested duration. Non-finite integration results return an error instead of non-finite signals.

## Ground-impact sampling

Ground contact is reported at the first requested output sample whose integrated height is below zero, not at the interpolated crossing time. That final sample's `y position` is clamped to 0, while its time, horizontal position, and velocities remain the values at the below-ground sample. Thus the last horizontal position can be slightly beyond the physical range. This preserves the previous projectile sampling behavior and is covered by `tests/physics.test.cjs`.

The panel rejects invalid local speed, angle, and gravity values before submitting. The Python solver runs in its own one-request child process, never in the mutable Script IDE kernel. The normal run service assigns a unique run ID and persists successful results under `runs/<run_id>/run.json`; failures are surfaced in the panel and Console.

There is no active C++ physics dispatch or C++ engine build prerequisite. The
legacy C++ projectile implementation was removed; the old Experiment C++ source
remains dormant and is not part of the application runtime.
