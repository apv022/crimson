#!/usr/bin/env python3
"""Where the inertias in arm.urdf and gripper.urdf come from. Standard library only.

    python3 models/inertia.py

Builds every link from simple solids with a stated density, prints mass,
centre of mass and inertia, and compares them with the model files. Exit status 1
if one disagrees by more than 0.1 %.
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


ALUMINIUM = 2700.0  # 6061, kg/m^3
DRIVE = 4500.0  # motor and gearbox as one cylinder: an effective density between copper, steel and air

# link: [(solid, centre in the link frame), ...]; joint axes are y except the base's z
LINKS = {
    "base": [(box(0.1, 0.1, 0.1, ALUMINIUM), (0, 0, 0.05))],
    "turntable": [(tube("z", 0.10, 0, 0.03, ALUMINIUM), (0, 0, 0.015)), (tube("y", 0.06, 0, 0.07, DRIVE), (0, 0, 0.06))],
    "upper_arm": [(tube("x", 0.040, 0.032, 0.30, ALUMINIUM), (0.15, 0, 0)), (tube("y", 0.044, 0, 0.05, DRIVE), (0.30, 0, 0))],
    "forearm": [(tube("x", 0.032, 0.026, 0.25, ALUMINIUM), (0.125, 0, 0)), (tube("y", 0.036, 0, 0.04, DRIVE), (0.25, 0, 0))],
    "hand": [(tube("x", 0.040, 0, 0.06, ALUMINIUM), (0.03, 0, 0))],
}


# The same arm with a gripper: a palm with its drive, and two sliding fingers.
GRIPPER = {**LINKS,
    "hand": [(tube("x", 0.040, 0, 0.03, DRIVE), (0.015, 0, 0)), (box(0.02, 0.11, 0.03, ALUMINIUM), (0.04, 0, 0))],
    "left_finger": [(box(0.06, 0.01, 0.025, ALUMINIUM), (0, 0.005, 0))],
    "right_finger": [(box(0.06, 0.01, 0.025, ALUMINIUM), (0, -0.005, 0))],
}
MODELS = {"arm.urdf": LINKS, "gripper.urdf": GRIPPER}


def main():
    here = os.path.dirname(os.path.abspath(__file__))
    bad = 0
    for model, links in MODELS.items():
        root = ET.parse(os.path.join(here, model)).getroot()
        wrong = 0
        for name, parts in links.items():
            mass, com, inertia = combine(parts)
            if model == "arm.urdf" or links[name] is not LINKS.get(name):
                print(f"{name:12} mass {mass:.6g} kg, centre {' '.join(f'{c:.6g}' for c in com)} m")
                print("             ixx %.6g iyy %.6g izz %.6g kg m^2" % tuple(inertia[:3]))
            node = root.find(f"link[@name='{name}']/inertial")
            file = [float(node.find("mass").get("value"))] + [float(x) for x in node.find("origin").get("xyz").split()]
            file += [float(node.find("inertia").get(k)) for k in ("ixx", "iyy", "izz")]
            for want, got in zip([mass] + com + inertia[:3], file):
                if abs(want - got) > 1e-3 * abs(want) + 1e-9:
                    wrong += 1
                    print(f"  MISMATCH: {model} has {got}, the solids give {want:.6g}")
        print(model, "disagrees" if wrong else "agrees")
        bad += wrong
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
