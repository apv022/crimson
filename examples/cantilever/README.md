# Cantilever beam

A 100 x 10 x 10 mm steel beam (E = 210 GPa, ν = 0.3) clamped at x = 0 with
100 N down at the free end. Gmsh makes 10-node tetrahedra and CalculiX solves.

| Study | What it shows |
| --- | --- |
| `deflection` | Tip deflection, bending stress and support force |
| `mesh-convergence` | 10, 5 and 2.5 mm elements, observed order and extrapolated value |

## Reference values

- Second moment of area: I = b h³/12 = 833.33 mm⁴.
- Euler-Bernoulli: δ = F L³/(3 E I) = 0.190476 mm.
- Timoshenko adds shear, F L/(k G A), with G = E/(2(1 + ν)) and Cowper's
  k = 10(1 + ν)/(12 + 11ν) = 0.8497: δ = 0.191933 mm.
- Bending stress on the top face at x = 50 mm: M c/I = 5000 · 5/833.33 = 30 MPa.
- Strain energy: F δ/2 = 9.597 mJ with the Timoshenko deflection.

## Results

With Gmsh 4.12.1 and CalculiX 2.21: δ = 0.19036 mm (0.06 % from
Euler-Bernoulli, 0.8 % from Timoshenko) and 29.998 MPa. The mesh study gives an
order near 2, an extrapolated 9.530 mJ and an estimated error of 0.13 % for the
finest mesh.

Why is the solid stiffer than Timoshenko's beam? The clamp also stops the end
face from changing shape (Poisson's effect), which beam theory leaves out. The
difference does not go away with a finer mesh, so the check allows 1 %.

The order is below what these elements reach on smooth problems (4 for the
energy) because of the singular stress at the edges of the clamp.

## Limits

- Never read the stress at the clamp: it grows with every finer mesh.
  `stress_exclusion` leaves out the first 10 mm.
- Beam theory suits long beams. For a length under about five times the height
  use the solid result, not the formula.
