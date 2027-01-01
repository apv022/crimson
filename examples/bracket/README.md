# Mounting bracket

An L-shaped M6 bracket, 60 x 50 x 50 mm and 5 mm thick, taken from dimensions
to a checked solid to stress. FreeCAD builds it, Gmsh meshes the STEP file and
CalculiX solves it, all inside one run for the stress studies.

| Study | What it shows |
| --- | --- |
| `dimensions` | Builds the solid, measures it back, exports STEP, STL and glTF |
| `wall-bending` | The full chain against beam theory |
| `stress` | The bracket bolted down with 200 N on the wall holes |
| `thickness-sweep` | Mass, deflection and stress for 4, 5, 6 and 8 mm |
| `import-step` | Measures `models/bracket-m6.step`, in aluminium |
| `bolted-assembly` | Bracket, plate and two bolts: no overlaps, 0.3 mm clearance |

`requirements.json` ties three of them to pass or fail rules. Needs FreeCAD,
Gmsh and CalculiX.

## Reference values

**Volume.** The profile is a base 60 x 5, a wall 45 x 5 above it and the corner
fillet r²(1 − π/4) with r = 6. It is extruded 50 mm and loses four 6.6 mm holes
through 5 mm:

    (300 + 225 + 36 (1 − π/4)) · 50 − 4 · π/4 · 6.6² · 5 = 25952.04 mm³

At 7850 kg/m³ that is 0.203724 kg.

**Wall bending.** The study uses a taller wall (85 mm) without a fillet, glued
down over the whole underside, with 100 N along x at a height of 75 mm. At
25 mm height the wall is a 50 x 5 mm strip in bending, far from its root and
from the holes:

    σ = 6 F a / (b t²) = 6 · 100 · 50 / (50 · 25) = 24 MPa

It is compression on the inner face. Measured: −23.79 MPa, 0.9 % off, inside
the 3 % allowed for a wide strip that beam theory treats as a narrow one.

**Edge distance.** EN 1993-1-8, Table 3.3 asks for at least 1.2 hole diameters
from a hole centre to the edge. The bracket has 1.89.

## Results to expect for `stress`

With FreeCAD 26.3, Gmsh 4.12.1 and CalculiX 2.21: deflection 0.063 mm, 28.7 MPa
away from the bolts, safety factor 8.2 on S235. With 4, 2.5 and 1.6 mm elements
the stress is 28.5, 28.7 and 28.9 MPa.

## Limits

- Bolts are not modelled. Hole walls are held rigidly, so the stress right at
  the base holes (76 MPa here) has no fixed value: it grows with a finer mesh.
  The studies leave out 5 mm around them. Check bolts and bearing by hand.
- In `wall-bending` the inside corner is sharp, so the stress there is not
  meaningful either; only the probe is.
- The base may lift freely between its bolts. A real plate underneath would
  help it on one side.
- Linear elastic only: no yielding, no fatigue, no buckling.
