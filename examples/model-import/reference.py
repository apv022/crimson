#!/usr/bin/env python3
"""Reference values for this example, from the dimensions alone. Standard
library only; README.md has the derivation.

    python3 reference.py
"""
from math import cos, pi, radians, sin, sqrt

g = 9.80665
L1, L2, H = 0.4, 0.3, 1.0             # lengths of the two bars, height of the pivot
m1, m2, m3 = 1.2, 0.6, 0.25           # upper bar, lower bar, ball at its end
W, T, R = 0.04, 0.02, 0.03            # bars are T (x) by W (y); radius of the ball


def box(m, x, y, z):
    return [m / 12 * (y * y + z * z), m / 12 * (x * x + z * z), m / 12 * (x * x + y * y)]


I1, I2, I3 = box(m1, T, W, L1), box(m2, T, W, L2), [0.4 * m3 * R * R] * 3

# Static: hinge angles q1 and q2 about +y. A bar that hangs along -z points to
# (-sin a, -cos a) in the x-z plane after a turn by a.
q1, q2 = radians(30), radians(45)
a1, a2 = q1, q1 + q2
at = lambda a, d: (-d * sin(a), -d * cos(a))
p1 = at(a1, L1 / 2)
e = at(a1, L1)                          # the elbow
p2 = tuple(x + y for x, y in zip(e, at(a2, L2 / 2)))
p3 = tuple(x + y for x, y in zip(e, at(a2, L2)))
m = m1 + m2 + m3
cx, cz = (sum(k * p[i] for k, p in ((m1, p1), (m2, p2), (m3, p3))) / m for i in (0, 1))
iyy = ixx = izz = ixz = 0.0
for k, I, a, p in ((m1, I1, a1, p1), (m2, I2, a2, p2), (m3, I3, a2, p3)):
    x, z = p[0] - cx, p[1] - cz
    # A turn by a about y mixes the x and z axes of each part.
    ixx += I[0] * cos(a) ** 2 + I[2] * sin(a) ** 2 + k * z * z
    izz += I[0] * sin(a) ** 2 + I[2] * cos(a) ** 2 + k * x * x
    ixz += (I[2] - I[0]) * sin(a) * cos(a) - k * x * z
    iyy += I[1] + k * (x * x + z * z)
print(f"total mass            {m:.6f} kg")
print(f"elbow                 {e[0]:.9f}, 0, {H + e[1]:.9f} m")
print(f"ball                  {p3[0]:.9f}, 0, {H + p3[1]:.9f} m")
print(f"centre of mass        {cx:.9f}, 0, {H + cz:.9f} m")
print(f"ixx iyy izz ixz       {ixx:.9f} {iyy:.9f} {izz:.9f} {ixz:.9f} kg m^2")

# Small swings: M a'' + K a = 0 in the absolute angles a1 and a2.
S = m2 * L2 / 2 + m3 * L2
M11 = I1[1] + m1 * (L1 / 2) ** 2 + (m2 + m3) * L1 ** 2
M22 = I2[1] + m2 * (L2 / 2) ** 2 + I3[1] + m3 * L2 ** 2
M12 = L1 * S
K1, K2 = g * (m1 * L1 / 2 + (m2 + m3) * L1), g * S
# det(K - w^2 M) = 0
A, B, C = M11 * M22 - M12 ** 2, -(K1 * M22 + K2 * M11), K1 * K2
for name, w2 in (("slow", (-B - sqrt(B * B - 4 * A * C)) / (2 * A)), ("fast", (-B + sqrt(B * B - 4 * A * C)) / (2 * A))):
    ratio = (K1 - w2 * M11) / (w2 * M12)  # a2 / a1
    print(f"{name} swing           period {2 * pi / sqrt(w2):.8f} s, a2/a1 = {ratio:.8f}, hinge 2 over hinge 1 = {ratio - 1:.8f}")

# The suggestion for the gripper of incomplete.urdf: 60 x 40 x 20 mm of 2700 kg/m^3.
k = 2700 * 0.06 * 0.04 * 0.02
print(f"gripper               {k:.6f} kg, {' '.join(f'{v:.6e}' for v in box(k, 0.06, 0.04, 0.02))} kg m^2")
