# Electronics

Code: `internal/adapters/electronics`. Example: `examples/rlc`. Skill:
`skills/electronics`.

## Operations

| Operation | Needs | Risk | What it does |
| --- | --- | --- | --- |
| `circuit.op` | ngspice | safe | Operating point: node voltages, currents, power, transistor regions |
| `circuit.dc` | ngspice | safe | Sweep one V or I source: curve, steepest slope, threshold crossing |
| `circuit.tran` | ngspice | safe | Transient; for one step source also overshoot, rise and settling time, ringing and damping |
| `circuit.ac` | ngspice | safe | Gain and phase, peak, -3 dB points, bandwidth, Q |
| `circuit.import` | nothing | safe | Parse a .cir file and list it |
| `circuit.deck` | ngspice | code | Run a user's deck as written |
| `kicad.board` | nothing | safe | Outline, layers, footprints, nets, tracks, vias, pictures |
| `kicad.schematic` | nothing | safe | Parts, nets and sub-sheets of one sheet |
| `kicad.drc`, `kicad.erc` | kicad-cli 8+ | safe | KiCad's own rule checks as a table |

## Why the analyses are safe

ngspice decks can run shell commands. The four analyses never pass a file to
ngspice. They write a new deck, without a control block, from checked
references, node names, model names and numbers. ngspice runs with `-n`, so it
reads no `.spiceinit`, in the usual sandbox. `circuit.deck` does run the
user's file and is therefore `code` risk.

## Supported circuit parts

R, L, C, independent V and I (DC, AC, step, pulse, sine), diodes, bipolar
transistors (Gummel-Poon), level 1 MOSFETs, and an ideal op-amp: a voltage
source with a finite gain (default 1e6), no rails, no bandwidth limit, no
input current.

Built-in models: `diode`, `npn`, `pnp`, `nmos`, `pmos` are round textbook
numbers. `1n4148`, `2n3904` and `2n3906` use parameter sets that circulate in
public SPICE libraries. They were not compared with a datasheet.

The netlist parser reads: R L C with plain values and `ic=`, V and I with DC,
AC, PULSE and SIN, D and Q with one model name, M with a model, `w=` and
`l=`, E as an op-amp to ground, `.model` with numeric parameters, and `.op`,
`.tran`, `.ac`, `.dc` as suggestions for the study. The first line is always
the title. `.options` and `.temp` are ignored with a warning. Anything else
stops the import with its line number: subcircuits, `.param`, `.include`,
`.lib`, expressions, behavioural sources, and control blocks with anything
beyond plain run and output commands.

## When a result is refused

ngspice 42 exits with 0 after "singular matrix" and still writes numbers.
Crimson treats that as an error. Before that it refuses nodes without a DC
path to ground and loops of sources and inductors. A run that needed
ngspice's fallback methods carries a warning.

## KiCad

The reader is Crimson's own, with limits on size (48 MB), nesting and element
count. `kicad.schematic` traces wires, junctions, labels, power symbols and
hidden power pins on one sheet. It does not open sub-sheets, trace buses, or
name unnamed nets the way KiCad does. `kicad.board` does not check clearances
or connectivity, and draws unusual pads as rectangles.

`kicad.drc` and `kicad.erc` need version 8, where these commands and their
JSON reports arrived. Ubuntu 24.04 ships 7.0.11, which Crimson finds and
refuses with that reason.

## Tested

| What | With | Reference | Tolerance |
| --- | --- | --- | --- |
| Operating points | ngspice 42 | Divider, diode equation, square law, beta, op-amp gain | 1e-9 to 2e-3 |
| DC sweep | ngspice 42 | Diode equation, Ohm's law | 1e-6 to 1e-3 |
| Transient | ngspice 42 | RLC and RC formulas, pulse mean and rms | 1e-4 to 5e-3; waveform within 0.2 % of the step |
| Frequency response | ngspice 42 | RC corner, RLC f0, Q, bandwidth | 1e-5 to 1e-3 |
| Amplifier from a .cir file | ngspice 42 | Rc / (re + Re) at the simulated bias | 0.1 % of the dB value |
| `kicad.board` parser | KiCad 7.0.11 (its Python module) | 14 demo boards: counts, every pad position, track length, area | exact counts, 2 um, 1e-4, 1e-3 |
| `kicad.schematic` nets | KiCad 7.0.11 (netlist export) | 8 single-sheet demo schematics, 357 nets | identical pin sets |

The KiCad comparisons run when the `kicad` and `kicad-demos` packages are
installed and are skipped otherwise.

**Not verified:** `kicad.drc` and `kicad.erc` have never run against a real
kicad-cli 8 or newer. The report reader follows KiCad's source and is tested
with hand-written samples only. Files saved by KiCad 8, 9 and 10 were not
available either; the reader handles the differences known from the format.
Newer ngspice versions, such as Arch's, were not run.

## Install

| | Ubuntu 24.04 | Arch | Licence |
| --- | --- | --- | --- |
| ngspice | `sudo apt install ngspice` | `sudo pacman -S ngspice` | BSD-3-Clause and others |
| KiCad 8+ | see <https://www.kicad.org/download/ubuntu/> | `sudo pacman -S kicad` | GPL-3.0-or-later |

`NGSPICE_PATH` and `KICAD_CLI_PATH` point Crimson at another copy.

## Older circuit files

`migrate` turns the prototype's circuit JSON and `.crimson-circuit.json` files
into `circuit.tran` studies, sweep and probes included, and a supported `.cir`
file into a study that refers to it. The old files stay as they are.

## Sources

- ngspice flags: <https://man.archlinux.org/man/ngspice.1.en>
- KiCad command line: <https://docs.kicad.org/9.0/en/cli/cli.html>
- KiCad report layout: <https://docs.kicad.org/doxygen/rc__json__schema_8h_source.html>
- Rule checks on the command line since 8.0: <https://www.kicad.org/blog/2024/02/Version-8.0.0-Released/>
