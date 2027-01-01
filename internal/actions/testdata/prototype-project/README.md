# RC and spring tour

A small Crimson project that walks through the three built-in workflows.
Every run lands in the same run history (under **Runs** on the left), so
any runs can be overlaid in the plot and exported as CSV.

1. **Python.** Open `scripts/rc_theory.py` and press **Run** (Ctrl+Enter).
   **Output** shows what it printed, **Variables** lists what it computed,
   and its `crimson.plot()` call draws the textbook RC charging curve.
2. **Mass-spring.** Open `scenes/quarter-car.scene.json`. Edit the masses,
   springs and dampers, press **Run**, then **Sweep** to try five suspension
   damping values. The sweep's runs are overlaid automatically, and the
   scene animates the latest run.
3. **Circuit.** Open `circuits/rc-lowpass.crimson-circuit.json` and press
   **Run** to simulate it with ngspice. **Sweep** tries four values of R1.
   Tick runs to compare them, then **Export CSV** writes the plotted lines
   to `exports/`.

Tip: tick the `rc_theory.py` run and the `rc-lowpass` run together. Both
plot `V(out)`, and the analytic curve should sit right on top of ngspice.

`circuits/legacy-rlc.cir` is a plain SPICE netlist from the old Crimson
prototype. It opens and runs as is, and **Convert to Crimson circuit**
turns it into an editable circuit file.

Needs: Python 3 for the script, ngspice for the circuits. The spring scene
uses Crimson's built-in solver; set its solver to SciPy if you have SciPy.
