# Oscillators and rotation

Run any study from the workbench, or `crimson run STUDY -p PROJECT`.
`mass-spring`, `resonance`, `resonance-peak` and `quarter-car` use the built-in
solver and need nothing installed. The others need Python with NumPy and SciPy.

| Study | Reference | Tolerance |
| --- | --- | --- |
| mass-spring | f0 = sqrt(k/m) / 2 pi = 1.006584 Hz, z = c / (2 sqrt(k m)) = 0.158114, closed-form x(t) at every sample | 1e-6 of the peak |
| resonance | no amplitude above F / (2 z k sqrt(1 - z^2)) = 0.40032 m | upper bound |
| resonance-peak | 0.400320 m at f0 sqrt(1 - 2 z^2) = 0.981097 Hz | 0.01 % |
| quarter-car | det(K - w^2 M) = 0: 1.213174 Hz and 10.564216 Hz | 0.01 % |
| pendulum | T = 4 sqrt(L/g) K(k = sin 45 deg), K = 1.8540746773: 2.367842 s, 1.1803406 times the small-angle period | 0.0001 % |
| pendulum-amplitude | the same formula from 5 to 170 degrees | 1e-6 |
| double-pendulum | constant energy, constant rod length, two degrees of freedom | 1e-6 |
| tumbling-body | half period from Jacobi's elliptic solution; constant energy and angular momentum | 1e-6, 1e-7 |

`requirements.json` adds two design rules checked on the same runs.

Limits: the double pendulum is chaotic, so its final position depends on tiny
differences and is deliberately not checked. All bodies move without contact.
