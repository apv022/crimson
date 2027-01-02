---
name: electronics
description: Simulate circuits with ngspice and inspect KiCad files through Crimson. Use for bias points, DC sweeps, transients, filters, resonance and -3 dB points, for reading a SPICE .cir netlist, for summarising a .kicad_pcb or .kicad_sch file, and for KiCad ERC and DRC reports.
license: AGPL-3.0-only
compatibility: Needs Crimson. Circuit analyses need ngspice; kicad.erc and kicad.drc need kicad-cli 8 or newer. The other KiCad operations need nothing.
---

# Electronics

## Choose an operation

| Question | Operation |
| --- | --- |
| Voltages, currents and power at rest | `circuit.op` |
| Transfer curve, I-V curve, turn-on point | `circuit.dc` |
| What happens over time | `circuit.tran` |
| Gain, phase, resonance, -3 dB points | `circuit.ac` |
| What is in this .cir file | `circuit.import` |
| Run a complete SPICE deck as written | `circuit.deck` (needs the owner's approval) |
| Size, layers, nets and picture of a board | `kicad.board` |
| Parts and nets of one schematic sheet | `kicad.schematic` |
| Rule checks | `kicad.drc`, `kicad.erc` |

`sol do crimson.capability --operation circuit.tran --json` gives the input schema and the metrics.

## Commands

Commands are Sol actions. The MCP tool `crimson_ACTION` and `crimson do ACTION --json JSON`
take the same JSON.

```sh
sol do crimson.project_create --json --args '{"name": "demo", "example": "rlc"}'
sol do crimson.run --json --args '{"project": "demo", "study": "step-response", "wait": 50}'
sol do crimson.run --json --args '{"project": "demo", "operation": "circuit.op", "wait": 50, "params": {
  "components": [
    {"ref": "V1", "kind": "V", "n1": "in", "n2": "0", "value": "12 V"},
    {"ref": "R1", "kind": "R", "n1": "in", "n2": "out", "value": "2k"},
    {"ref": "R2", "kind": "R", "n1": "out", "n2": "0", "value": "1k"}]}}'
sol do crimson.run --json --args '{"project": "demo", "operation": "circuit.tran", "wait": 50, "params": {
  "netlist": "circuits/rlc.cir", "stop": "3 ms", "step": "0.5 us"}}'
```

## Components

- Kinds: R L C V I D Q M OPAMP. A reference starts with its kind letter
  (`R1`, `Q2`); an op-amp can have any name.
- Terminals `n1` to `n4` in SPICE order. V, I: plus, minus. D: anode,
  cathode. Q: collector, base, emitter. M: drain, gate, source, bulk.
  OPAMP: plus input, minus input, output.
- Node `0` or `gnd` is ground and must exist.
- Values: a number in SI units, `"4.7 uF"`, or `"4.7u"`. In `components`,
  `M` is mega. In a .cir file SPICE rules hold: `M` is milli and `MEG` is mega.
- Models: `diode`, `1n4148`, `npn`, `pnp`, `2n3904`, `2n3906`, `nmos`,
  `pmos`, or your own in `models`.
- Sources: `value` is the DC level. `waveform` is `dc`, `step` (0 to value),
  `pulse` (low, high, width, period) or `sine` (offset, amplitude, frequency).
- Sweep a part with `"param": "components[R1].value"`, or `values.R1` when the
  circuit comes from a `netlist` file.

## Signals and signs

- `output` names what the metrics describe: `out`, `V(a,b)` or `I(R1)`.
- A current flows from the first terminal through the part to the second. A
  source that delivers power therefore shows a negative current.
- Gain is output over the AC input, in dB. With a current output and a voltage
  source, 0 dB is 1 S.

## Known answers

- Divider above: `output` 4 V, `i_v1` -4 mA, `power_supplied` 48 mW.
- `rlc` example: resonance 5032.92 Hz, Q 3.162, bandwidth 1591.5 Hz,
  overshoot 60.47 %, damping ratio 0.1581.
- RC low-pass, 1 kohm and 1 uF: `f_3db_high` 159.15 Hz, 10 to 90 % rise time
  2.197 ms.

## Check before you trust a result

- Transient: `step` at most 1/50 of the fastest period, and `stop` long enough
  that no "has not settled" warning appears. Halve `step` and compare.
- Frequency response: more `points` when the warning about few points shows.
  Resonance is the peak of the current. The capacitor voltage peaks lower.
- `damping_ratio` only means that for a second-order response.
- Part models are typical values, not datasheet limits. Nothing checks power
  ratings or breakdown.
- A motor that moves something (back-EMF, gear, load, heat) is a joint of the
  skill `robotics-simulation`, which takes the winding from a netlist.

## Errors

| Message | Do this |
| --- | --- |
| no DC path to ground | Add a large resistor (1 Gohm) from that node to ground |
| loop of inductors and voltage sources | Add a small series resistance |
| no unique solution, singular matrix | Look for floating nodes or conflicting sources |
| Timestep too small | Check source values, add realistic series resistance or rise times |
| not supported here; use circuit.deck | The file needs full SPICE. Rewrite the part, or ask the owner to approve `circuit.deck` |
| KiCad 8 or newer is not available | Use `kicad.board` and `kicad.schematic`, which do not replace the rule checks |

`kicad.board` and `kicad.schematic` report what a file says. They are not rule
checks, so never report a design as checked on their word.
