Example projects run by the real solvers. Taken on a cloud machine with
headless Chromium, and the desktop window under Xvfb without a GPU.

- `window.png`: the native window, list of projects
- `study.png`: cantilever study (Gmsh and CalculiX)
- `run.png`: bracket strength run (FreeCAD, Gmsh and CalculiX)
- `cavity.png`: lid-driven cavity at Re 1000 (OpenFOAM)
- `dark.png`: double pendulum (Python), dark mode
- `approvals.png`: an agent asking to run a script
- `phone.png`: RLC step response (ngspice) at 390 px wide, emulated

The simulation lab, MuJoCo runs of the example projects, saved by
`scripts/ui_check.py OUT --docs`:

- `lab-arm-dark.png`: the robot arm lifts the block, with the contact forces
- `lab-rover-dark.png`: the rover in its course, with its lidar rays
- `lab-quadcopter-dark.png`: the quadcopter on its flight around the room
- `lab-setup-dark.png`: setting up an experiment, with changes not saved yet
- `lab-compare-light.png`: two motions of the arm over one another
- `lab-live-dark.png`: live values of a running flight
- `lab-phone-run.png`, `lab-phone-setup.png`: at 390 px wide, emulated
