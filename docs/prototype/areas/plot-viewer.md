# Plot / Signal Viewer

The Plot panel visualizes the signals on the newest run while leaving the shared
`CrimsonRun` and `CrimsonSignal` contracts unchanged.

## Data handling

- Signals are treated as untrusted input. Missing/non-array signal collections,
  malformed signals, mismatched `time`/`values` lengths, and non-finite numbers
  do not crash the viewer or enter ECharts as `NaN`/infinity.
- A signal uses only aligned `time` and `values` entries. Non-finite pairs become
  gaps in the line; unmatched array tails are ignored. Signals with no finite
  pairs are omitted, and the panel reports how many signals and samples were
  plotted.
- Each distinct signal unit gets a separate value axis. Signals with the same
  unit share that axis; an empty unit is grouped as unitless. This prevents
  positions (for example, `m`) and velocities (for example, `m/s`) from being
  presented on one misleading scale.
- The existing `experiment-lab` producer stores its sweep variable (launch speed
  in `m/s`) in `CrimsonSignal.time`. The viewer labels that run's independent
  axis as **Launch speed (m/s)**. The `physics2d` producer is labeled **Time
  (s)**; unknown tools use the neutral **Independent variable** label.

## Verification

Focused transformation and UI coverage lives in
`renderer/src/panels/PlotPanel.test.tsx` and can be run with:

```sh
npx vitest run renderer/src/panels/PlotPanel.test.tsx
```
