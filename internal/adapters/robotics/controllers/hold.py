"""Holds joints in place with a PID loop, or holds constant commands.

{"type": "hold",
 "commands": {"fan": 300},              constant command per actuator (V, N*m or rad/s)
 "start": 0.1,                          s, when the constant commands begin (default 0)
 "targets": {"shoulder": "30 deg"},     per joint; default: where each joint starts
 "kp": 200, "ki": 50, "kd": 10}         N*m/rad, N*m/(rad*s), N*m*s/rad; one number or {joint: number}

The loop works in joint torque; for a dc-motor, command_for turns it into volts.
It reads the joint's encoder, or the truth with "state": "truth".
"""
import math


class Loop:
    def __init__(self, ctx, actuator, cfg):
        joint = ctx.joints[actuator.joint]
        self.actuator, self.joint = actuator, joint.name
        self.sensor = None if cfg.get("state") == "truth" else ctx.encoder_of(joint.name)
        if self.sensor is None and cfg.get("state") != "truth":
            raise ValueError(f'hold: joint {joint.name!r} has no encoder; add one, or set "state": "truth"')
        self.target = number(cfg.get("targets", {}).get(joint.name, joint.initial), "target of " + joint.name)
        self.kp, self.ki, self.kd = (gain(cfg, k, joint.name) for k in ("kp", "ki", "kd"))
        self.dt = ctx.control_dt
        self.tau = 2 * self.dt  # filter on the speed estimate
        self.last, self.speed, self.sum = None, 0.0, 0.0

    def update(self, obs):
        q = obs["truth"].q(self.joint) if self.sensor is None else obs[self.sensor]
        if self.last is not None:
            self.speed += (q - self.last - self.speed * self.dt) / (self.tau + self.dt)
        self.last = q
        err = self.target - q
        want = self.kp * err + self.ki * (self.sum + err * self.dt) - self.kd * self.speed
        cmd = self.actuator.command_for(want, self.speed)
        if abs(cmd) <= self.actuator.limit or err * want < 0:  # no wind-up at the limit
            self.sum += err * self.dt
        return cmd


def number(v, what):
    if isinstance(v, bool) or not isinstance(v, (int, float)) or not math.isfinite(v):
        raise ValueError(f"hold: {what} must be a number, got {v!r}")
    return float(v)


def gain(cfg, key, joint):
    v = cfg.get(key, 0)
    return number(v.get(joint, 0) if isinstance(v, dict) else v, f"{key} of {joint}")


class Controller:
    def __init__(self, ctx):
        cfg = ctx.cfg
        unknown = set(cfg) - {"type", "rate", "state", "commands", "targets", "kp", "ki", "kd", "start"}
        if unknown:
            raise ValueError(f"hold: unknown field {sorted(unknown)[0]!r}")
        self.commands = {k: number(v, "command of " + k) for k, v in (cfg.get("commands") or {}).items()}
        self.start = number(cfg.get("start", 0), "start")
        for name in self.commands:
            if name not in ctx.actuators:
                raise ValueError(f"hold: there is no actuator {name!r}")
        for name in cfg.get("targets") or {}:
            if ctx.actuator_of(name) is None:
                raise ValueError(f"hold: joint {name!r} has no actuator")
        rest = [a for a in ctx.actuators.values() if a.joint and a.name not in self.commands]
        self.loops = []
        if any(cfg.get(k) for k in ("kp", "ki", "kd")):
            self.loops = [Loop(ctx, a, cfg) for a in rest]
        elif not self.commands:
            raise ValueError("hold: give gains (kp, ki, kd) or constant commands")

    def update(self, t, obs):
        out = {loop.actuator.name: loop.update(obs) for loop in self.loops}
        if t >= self.start - 1e-12:
            out.update(self.commands)
        return out
