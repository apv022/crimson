# Heat conduction

Needs Python with NumPy and SciPy.

| Study | Reference | Tolerance |
| --- | --- | --- |
| nafems-t4 | NAFEMS benchmark T4: 18.25 degC at point E (0.6 m, 0.2 m) | 1 % |
| slab-heating | peak T_wall + q L^2 / (8 k) = 350 degC; q L / 2 = 200 kW/m^2 leaves each face | 0.05 K, 0.1 % |
| slab-convergence | the same slab with 11, 21, 41 and 81 cells: second order, extrapolating to 350 degC | none, read the order |
| cooling-wall | Bi = 1, Fo = 1: 1.1191 exp(-0.8603^2) of the start excess = 53.39 degC; and the full series over the wall | 0.1 %, 1e-5 |

The material values are round numbers that give clean Biot and Fourier numbers,
not a real material. In T4 the temperature jumps at the lower right corner, so
values close to that corner converge more slowly than elsewhere.
