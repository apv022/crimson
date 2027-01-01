#!/usr/bin/env python3
"""Where the inertias in rover.xml come from. Standard library only.

    python3 models/inertia.py

Builds the chassis and wheels from simple solids with a stated density, prints
mass, centre of mass and inertia, and compares them with rover.xml. Exit status
1 if the model file disagrees.
"""
import math
import os
import sys
import xml.etree.ElementTree as ET


def tube(axis, outer, inner, length, density):
    """A hollow cylinder (inner = 0: solid); diameters and length in metres."""
    ro, ri = outer / 2, inner / 2
    m = density * math.pi * (ro**2 - ri**2) * length
    along = m * (ro**2 + ri**2) / 2
    across = m * (3 * (ro**2 + ri**2) + length**2) / 12
    return m, [along if a == axis else across for a in "xyz"]


def box(a, b, c, density):
    """A solid block with full edges a, b, c."""
    m = density * a * b * c
    return m, [m * (b * b + c * c) / 12, m * (a * a + c * c) / 12, m * (a * a + b * b) / 12]


def combine(parts):
    """Mass, centre and inertia about the centre (xx, yy, zz, xy, xz, yz) of
    [((mass, [ixx, iyy, izz]), (x, y, z) or (x, y, z, yaw)), ...]: the parallel-axis theorem."""
    mass = sum(p[0][0] for p in parts)
    com = [sum(p[0][0] * p[1][k] for p in parts) / mass for k in range(3)]
    out = [0.0] * 6
    for (m, i), at in parts:
        d = [at[k] - com[k] for k in range(3)]
        i = list(i) + [0.0]  # ixx iyy izz ixy
        if len(at) > 3:  # turned about z
            c, s = math.cos(at[3]), math.sin(at[3])
            i = [c * c * i[0] + s * s * i[1], s * s * i[0] + c * c * i[1], i[2], c * s * (i[0] - i[1])]
        out[0] += i[0] + m * (d[1] ** 2 + d[2] ** 2)
        out[1] += i[1] + m * (d[0] ** 2 + d[2] ** 2)
        out[2] += i[2] + m * (d[0] ** 2 + d[1] ** 2)
        out[3] += i[3] - m * d[0] * d[1]
        out[4] -= m * d[0] * d[2]
        out[5] -= m * d[1] * d[2]
    return mass, com, out


MODEL = "rover.xml"
ALUMINIUM = 2700.0  # kg/m^3
STEEL = 7850.0
BATTERY = 2200.0  # lithium-ion pack with its case, effective
DRIVE = 4500.0  # motor and gearbox as one cylinder, effective
PLASTIC = 1200.0
RUBBER = 1100.0


def ball(radius, density):
    m = density * 4 / 3 * math.pi * radius**3
    return m, [0.4 * m * radius**2] * 3


# body: [(solid, centre in the body frame), ...]; the chassis frame is midway between the wheels
BODIES = {
    "chassis": [
        (box(0.24, 0.16, 0.003, ALUMINIUM), (0.03, 0, 0.02)),
        (box(0.15, 0.07, 0.05, BATTERY), (0.04, 0, 0.0465)),
        (tube("y", 0.03, 0, 0.05, DRIVE), (0, 0.055, 0)),
        (tube("y", 0.03, 0, 0.05, DRIVE), (0, -0.055, 0)),
        (tube("z", 0.07, 0, 0.04, PLASTIC), (0.03, 0, 0.0915)),
        (ball(0.015, STEEL), (0.12, 0, -0.025)),
    ],
    "left_wheel": [(tube("y", 0.08, 0, 0.025, RUBBER), (0, 0, 0))],
    "right_wheel": [(tube("y", 0.08, 0, 0.025, RUBBER), (0, 0, 0))],
}


def main():
    here = os.path.dirname(os.path.abspath(__file__))
    root = ET.parse(os.path.join(here, MODEL)).getroot()
    bad = 0
    for name, parts in BODIES.items():
        mass, com, inertia = combine(parts)
        print(f"{name:12} mass {mass:.6g} kg, centre {' '.join(f'{c:.6g}' for c in com)} m")
        print("             ixx %.6g iyy %.6g izz %.6g ixy %.3g ixz %.3g iyz %.3g kg m^2" % tuple(inertia))
        node = root.find(f".//body[@name='{name}']/inertial")
        file = [float(node.get("mass"))] + [float(x) for x in node.get("pos").split()]
        file += [float(x) for x in node.get("fullinertia").split()]
        scale = [mass] * 4 + [max(inertia[:3])] * 6
        for want, got, s in zip([mass] + com + inertia, file, scale):
            if abs(want - got) > 1e-4 * s:
                bad += 1
                print(f"  MISMATCH: {MODEL} has {got}, the solids give {want:.6g}")
    print(MODEL, "disagrees" if bad else "agrees")
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
