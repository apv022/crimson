#!/usr/bin/env python3
"""Where the inertias in quad.xml come from. Standard library only.

    python3 models/inertia.py

Builds the frame from simple solids with a stated density, prints mass, centre
of mass and inertia, and compares them with quad.xml. Exit status 1 if the model
file disagrees.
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


MODEL = "quad.xml"
CARBON = 1600.0  # carbon-fibre laminate, kg/m^3
BATTERY = 2000.0  # lithium-polymer pack, effective
BOARD = 1500.0  # flight controller and speed controllers, effective
MOTOR = 3000.0  # brushless motor with its propeller, effective
PLASTIC = 1200.0

R = 0.14  # motor axis from the centre
Q = math.pi / 4


def ring(radius, z, solid):
    """Four equal solids at 45, 135, 225 and 315 degrees, each turned with its arm."""
    return [(solid, (radius * math.cos(Q + k * 2 * Q), radius * math.sin(Q + k * 2 * Q), z, Q + k * 2 * Q)) for k in range(4)]


BODIES = {
    "quad": [
        (box(0.09, 0.09, 0.004, CARBON), (0, 0, 0)),
        (box(0.075, 0.035, 0.03, BATTERY), (0, 0, -0.017)),
        (box(0.036, 0.036, 0.015, BOARD), (0, 0, 0.0095)),
    ]
    + ring(0.09, 0, box(0.10, 0.012, 0.006, CARBON))
    + ring(R, 0.012, tube("z", 0.028, 0, 0.018, MOTOR))
    + ring(0.10, -0.028, tube("z", 0.008, 0, 0.05, PLASTIC)),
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
