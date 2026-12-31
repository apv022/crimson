# Linear system: loaded spring chain

Five equal masses sit between six equal springs whose ends are fixed. Each
mass is pushed with F = 10 N, and each spring has k = 2000 N/m.

| Study | Shows | Reference |
| --- | --- | --- |
| displacements | `math.linear` with K and f from files | u_i = (F/k) i (6 - i)/2: 12.5, 20, 22.5, 20, 12.5 mm |
| frequencies | `math.eigen` with K and M, k and m as named constants | f_i = (1/pi) sqrt(k/m) sin(i pi/12), m = 0.5 kg |
| stiffness-sweep | the same matrix for k from 1 to 5 kN/m | x_3 falls as 1/k |
| ill-conditioned | what a large condition number does | 5 by 5 Hilbert matrix, exact solution 1, determinant 1/266716800000 |

**Where the references come from.** Balance of mass i gives
-u_(i-1) + 2 u_i - u_(i+1) = F/k with u_0 = u_6 = 0, which the parabola above
satisfies exactly. The eigenvalues of that matrix are 4 sin^2(i pi/12), so the
condition number is sin^2(5 pi/12)/sin^2(pi/12) = cot^2(pi/12) = 13.928.

Each run draws the solution, the singular values and the matrix, and reports
the residual, the condition number and a bound on the relative error.

**Limits.** Dense matrices only. No damping in the frequencies. Displacements
are in metres because the files are in newtons and metres; Crimson does not
convert file columns.
