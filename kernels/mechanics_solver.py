#!/usr/bin/env python3
"""One-request SciPy solver for Crimson's small 2D mechanics models."""

import json
import math
import sys


MAX_INTERVALS = 100_000
MAX_BODIES = 32


class MechanicsInputError(ValueError):
    pass


def finite_number(params, name, default=None):
    value = params.get(name, default)
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        raise MechanicsInputError(f"{name} must be a finite number")
    value = float(value)
    if not math.isfinite(value):
        raise MechanicsInputError(f"{name} must be a finite number")
    return value


def output_times(duration, cadence):
    """Build a cadence grid and always include the exact requested endpoint."""
    ratio = duration / cadence
    if not math.isfinite(ratio):
        raise MechanicsInputError(f"output cadence exceeds the {MAX_INTERVALS} interval limit")

    rounded_intervals = round(ratio)
    lands_on_end = rounded_intervals > 0 and math.isclose(ratio, rounded_intervals, rel_tol=1e-14)
    interval_count = rounded_intervals if lands_on_end else math.ceil(ratio)
    if interval_count > MAX_INTERVALS:
        raise MechanicsInputError(f"output cadence exceeds the {MAX_INTERVALS} interval limit")

    regular_intervals = rounded_intervals - 1 if lands_on_end else math.floor(ratio)
    times = [0.0]
    for index in range(1, regular_intervals + 1):
        sample_time = index * cadence
        if sample_time < duration and sample_time > times[-1]:
            times.append(sample_time)
    if duration > times[-1]:
        times.append(duration)
    return times


def load_scipy():
    try:
        from scipy.integrate import solve_ivp
    except ImportError as error:
        raise RuntimeError(
            "SciPy is not installed for the Crimson simulation solver. Run "
            "./kernels/setup-mechanics.sh to install it in the project-local .venv, "
            "or set CRIMSON_PYTHON to an interpreter with SciPy."
        ) from error
    return solve_ivp


def integrate(solve_ivp, derivative, duration, initial_state, sample_times, model_name):
    try:
        solution = solve_ivp(
            derivative,
            (0.0, duration),
            initial_state,
            method="DOP853",
            t_eval=sample_times,
            rtol=1e-9,
            atol=1e-11,
        )
    except Exception as error:
        raise RuntimeError(f"SciPy {model_name} integration failed: {error}") from error
    if not solution.success:
        raise RuntimeError(f"SciPy {model_name} integration failed: {solution.message}")
    if solution.y.shape[1] != len(sample_times) or not all(
        math.isfinite(float(value)) for row in solution.y for value in row
    ):
        raise RuntimeError(f"{model_name} integration produced a non-finite state")
    return solution


def solve_projectile(params, solve_ivp=None):
    speed = finite_number(params, "speed")
    angle_degrees = finite_number(params, "angle")
    gravity = finite_number(params, "gravity", 9.81)
    duration = finite_number(params, "duration")
    cadence = finite_number(params, "dt")
    if speed <= 0:
        raise MechanicsInputError("speed must be positive")
    if gravity <= 0:
        raise MechanicsInputError("gravity must be positive")
    if duration <= 0:
        raise MechanicsInputError("duration must be positive")
    if cadence <= 0:
        raise MechanicsInputError("dt (output cadence) must be positive")

    angle = math.radians(math.remainder(angle_degrees, 360.0))
    initial_state = [0.0, 0.0, speed * math.cos(angle), speed * math.sin(angle)]
    if not all(math.isfinite(value) for value in initial_state):
        raise RuntimeError("projectile initial state exceeds finite numeric range")

    def derivative(_time, state):
        return [state[2], state[3], 0.0, -gravity]

    sample_times = output_times(duration, cadence)
    solution = integrate(solve_ivp or load_scipy(), derivative, duration, initial_state, sample_times, "projectile")

    # Keep the legacy output convention: retain the first sampled point below
    # ground, clamp only its displayed height, then stop the trajectory.
    impact_index = next((index for index, y_value in enumerate(solution.y[1]) if y_value < 0), None)
    end_index = impact_index + 1 if impact_index is not None else len(sample_times)
    times = [float(value) for value in solution.t[:end_index]]
    x_values = [float(value) for value in solution.y[0, :end_index]]
    y_values = [max(0.0, float(value)) for value in solution.y[1, :end_index]]
    vx_values = [float(value) for value in solution.y[2, :end_index]]
    vy_values = [float(value) for value in solution.y[3, :end_index]]
    if not all(math.isfinite(value) for series in (x_values, y_values, vx_values, vy_values) for value in series):
        raise RuntimeError("projectile integration produced a non-finite state")

    return {
        "ok": True,
        "tool_id": "physics2d",
        "title": "2D projectile",
        "run_id": "physics2d",
        "metadata": {
            "speed_m_s": speed,
            "angle_degrees": angle_degrees,
            "apogee_m": max(y_values),
        },
        "signals": [
            {"label": "x position", "unit": "m", "time": times, "values": x_values},
            {"label": "y position", "unit": "m", "time": times, "values": y_values},
            {"label": "x velocity", "unit": "m/s", "time": times, "values": vx_values},
            {"label": "y velocity", "unit": "m/s", "time": times, "values": vy_values},
        ],
    }


def parse_body(body, index, shared_params):
    if not isinstance(body, dict):
        raise MechanicsInputError(f"bodies[{index}] must be an object")
    mass = finite_number(body, "mass")
    inertia = finite_number(body, "inertia")
    gravity = finite_number(body, "gravity", shared_params.get("gravity", 9.81))
    torque = finite_number(body, "torque", 0.0)
    if mass <= 0:
        raise MechanicsInputError(f"bodies[{index}].mass must be positive")
    if inertia <= 0:
        raise MechanicsInputError(f"bodies[{index}].inertia must be positive")
    if gravity < 0:
        raise MechanicsInputError(f"bodies[{index}].gravity must be non-negative")

    state_names = ("x", "y", "theta", "vx", "vy", "omega")
    initial_state = [finite_number(body, name, 0.0) for name in state_names]
    forces = body.get("forces", shared_params.get("forces", []))
    if not isinstance(forces, list):
        raise MechanicsInputError(f"bodies[{index}].forces must be an array")
    parsed_forces = []
    for force_index, force in enumerate(forces):
        if not isinstance(force, dict):
            raise MechanicsInputError(f"bodies[{index}].forces[{force_index}] must be an object")
        parsed_forces.append(tuple(
            finite_number(force, name)
            for name in ("fx", "fy", "point_x", "point_y")
        ))

    name = body.get("name", f"Body {index + 1}")
    if not isinstance(name, str) or not name.strip():
        raise MechanicsInputError(f"bodies[{index}].name must be a non-empty string")
    return {
        "name": name.strip(),
        "mass": mass,
        "inertia": inertia,
        "gravity": gravity,
        "torque": torque,
        "state": initial_state,
        "forces": parsed_forces,
    }


def solve_mechanics(params, solve_ivp=None):
    duration = finite_number(params, "duration")
    cadence = finite_number(params, "dt")
    if duration <= 0:
        raise MechanicsInputError("duration must be positive")
    if cadence <= 0:
        raise MechanicsInputError("dt (output cadence) must be positive")

    if "bodies" in params:
        bodies = params["bodies"]
        if not isinstance(bodies, list) or not bodies:
            raise MechanicsInputError("bodies must be a non-empty array")
        if len(bodies) > MAX_BODIES:
            raise MechanicsInputError(f"bodies cannot contain more than {MAX_BODIES} bodies")
    else:
        bodies = [params]
    parsed_bodies = [parse_body(body, index, params) for index, body in enumerate(bodies)]
    initial_state = [value for body in parsed_bodies for value in body["state"]]

    def derivative(_time, state):
        derivatives = []
        for index, body in enumerate(parsed_bodies):
            offset = index * 6
            _x, _y, theta, vx, vy, omega = state[offset:offset + 6]
            del _x, _y
            cosine = math.cos(theta)
            sine = math.sin(theta)
            force_x = 0.0
            force_y = -body["mass"] * body["gravity"]
            net_torque = body["torque"]
            for fx, fy, point_x, point_y in body["forces"]:
                force_x += fx
                force_y += fy
                # Rotate the body-frame lever arm before computing world-frame r x F.
                lever_x = cosine * point_x - sine * point_y
                lever_y = sine * point_x + cosine * point_y
                net_torque += lever_x * fy - lever_y * fx
            derivatives.extend([
                vx, vy, omega,
                force_x / body["mass"],
                force_y / body["mass"],
                net_torque / body["inertia"],
            ])
        return derivatives

    sample_times = output_times(duration, cadence)
    solution = integrate(solve_ivp or load_scipy(), derivative, duration, initial_state, sample_times, "mechanics")
    times = [float(value) for value in solution.t]
    signal_specs = (
        (0, "x position", "m"),
        (1, "y position", "m"),
        (2, "orientation", "rad"),
        (3, "x velocity", "m/s"),
        (4, "y velocity", "m/s"),
        (5, "angular velocity", "rad/s"),
    )
    signals = []
    for body_index, body in enumerate(parsed_bodies):
        prefix = "" if len(parsed_bodies) == 1 else f"{body['name']} · "
        offset = body_index * 6
        for state_index, label, unit in signal_specs:
            signals.append({
                "label": f"{prefix}{label}",
                "unit": unit,
                "time": times,
                "values": [float(value) for value in solution.y[offset + state_index]],
            })

    metadata = {
        "mass_kg": parsed_bodies[0]["mass"],
        "moment_of_inertia_kg_m2": parsed_bodies[0]["inertia"],
        "gravity_m_s2": parsed_bodies[0]["gravity"],
        "force_count": len(parsed_bodies[0]["forces"]),
        "duration_s": duration,
        "output_cadence_s": cadence,
    }
    if len(parsed_bodies) > 1:
        metadata["body_count"] = len(parsed_bodies)
        metadata["bodies"] = [{
            "name": body["name"],
            "mass_kg": body["mass"],
            "moment_of_inertia_kg_m2": body["inertia"],
            "gravity_m_s2": body["gravity"],
            "force_count": len(body["forces"]),
        } for body in parsed_bodies]

    return {
        "ok": True,
        "tool_id": "mechanics",
        "title": "Planar free rigid body" if len(parsed_bodies) == 1 else "Planar free rigid bodies",
        "run_id": "mechanics",
        "metadata": metadata,
        "signals": signals,
    }


def solve_experiment(params, solve_ivp=None):
    low = finite_number(params, "speed_min")
    high = finite_number(params, "speed_max")
    angle = finite_number(params, "angle", 45.0)
    target = finite_number(params, "minimum_apogee", 10.0)
    samples = params.get("samples", 8)
    if low <= 0 or high <= 0:
        raise MechanicsInputError("speed bounds must be positive finite values")
    if high <= low:
        raise MechanicsInputError("maximum speed must be greater than minimum speed")
    if angle < 0 or angle > 90:
        raise MechanicsInputError("launch angle must be between 0 and 90 degrees")
    if target < 0:
        raise MechanicsInputError("minimum apogee must be non-negative")
    if isinstance(samples, bool) or not isinstance(samples, int) or samples < 2 or samples > 100:
        raise MechanicsInputError("sample count must be an integer from 2 to 100")

    speeds = [low + (high - low) * index / (samples - 1) for index in range(samples)]
    apogees = []
    for speed in speeds:
        run = solve_projectile({
            "speed": speed,
            "angle": angle,
            "gravity": 9.81,
            "duration": 30.0,
            "dt": 0.02,
        }, solve_ivp)
        apogees.append(run["metadata"]["apogee_m"])
    passed = sum(height >= target for height in apogees)
    return {
        "ok": True,
        "tool_id": "experiment-lab",
        "title": "Launch-speed sweep",
        "run_id": "experiment-lab",
        "metadata": {
            "samples": samples,
            "minimum_apogee_m": target,
            "passed": passed,
            "failed": samples - passed,
        },
        "signals": [
            {"label": "apogee vs launch speed", "unit": "m", "time": speeds, "values": apogees},
            {"label": "requirement threshold", "unit": "m", "time": speeds, "values": [target] * samples},
        ],
    }


def solve(request):
    if not isinstance(request, dict):
        raise MechanicsInputError("request must be an object")
    tool = request.get("tool")
    params = request.get("params")
    if not isinstance(params, dict):
        raise MechanicsInputError("params must be an object")
    if tool == "physics2d":
        return solve_projectile(params)
    if tool == "mechanics":
        return solve_mechanics(params)
    if tool == "experiment":
        return solve_experiment(params)
    raise MechanicsInputError('request tool must be "physics2d", "mechanics", or "experiment"')


def main():
    try:
        line = sys.stdin.readline()
        request = json.loads(line)
        result = solve(request)
        print(json.dumps(result, allow_nan=False, separators=(",", ":")))
        return 0
    except Exception as error:
        print(json.dumps({"ok": False, "error": str(error)}, allow_nan=False, separators=(",", ":")))
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
