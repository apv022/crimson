---
name: embedded
description: Compile AVR (Arduino Uno class) firmware in a Crimson project, run it on a simulated board with voltages on its analog pins and text on its serial port, and check the readings, pin frequencies and memory use. Also Arduino sketches, recording a serial port and flashing a board, which need the owner's approval every time. Use for microcontroller firmware, serial output or sensor simulation.
---

# Embedded work in Crimson

Prefer simulation. Real devices are only for when the owner asks for them.

Commands are Sol actions. The MCP tool `crimson_ACTION` and `crimson do ACTION --json JSON`
take the same JSON.
`sol do crimson.capability --operation avr.simulate --json` gives the input schema and the metrics.

## Compile

```sh
sol do crimson.run --json --args '{"project": "P", "operation": "avr.build", "wait": 50, "params": {"dir": "firmware"}}'
```

Files: `out/firmware.elf` and `out/firmware.hex`. Metrics: `flash_used`,
`flash_percent`, `ram_used`, `ram_percent`. Defaults: `atmega328p`, 16 MHz
(`F_CPU` is defined for you). Static RAM leaves out the stack; keep it well
under 100 %.

## Simulate

```sh
sol do crimson.run --json --args '{"project": "P", "operation": "avr.simulate", "wait": 50, "params": {
  "dir": "firmware", "duration": "12 s",
  "analog": [{"channel": 0, "offset": "0.75 V", "amplitude": "50 mV", "frequency": "0.5 Hz"}],
  "pins": ["B5"], "input": "?", "input_at": "1 s"}}'
```

- Print `name=value` or `name=valueunit` lines (`temp=25.02degC`). Each name
  gets a plot and the metrics `temp_mean`, `_min`, `_max`, `_last`, `_samples`,
  `_period`. Lines without a number are kept as text.
- A watched pin gives `pin_b5_frequency`, `pin_b5_duty`, `pin_b5_rises`.
- End test firmware with `cli(); sleep_enable(); sleep_cpu();`. The run then
  stops at once and `stopped` is 1. Otherwise it lasts `duration`.
- Wait for the UART's data register to be empty before sleeping, or the last
  character is lost.

Test case:

```sh
sol do crimson.project_create --json --args '{"name": "sensor", "example": "serial"}'
sol do crimson.run --json --args '{"project": "sensor", "study": "sensor", "wait": 50}'
```

All nine checks pass, with `temp_mean` 24.87 degC
(reference 25 ± 0.2), `temp_period` 0.1 s and `pin_b5_frequency` 5 Hz.

What it cannot show: a wrong baud rate, electrical problems, other chips on a
bus, power use. Say so when you report results.

## Arduino sketches

`arduino.build` with `{"dir":"Hello","fqbn":"arduino:avr:uno"}`; the folder must
hold `Hello.ino`. If the core is missing, the message gives the command: pass it
to the owner. An `.elf` it makes for an Uno can go to `avr.simulate` as
`firmware`, after copying it into the project.

## Real devices

`serial.monitor` (`{"port":"/dev/ttyACM0","baud":9600,"duration":"10 s"}`) and
`avr.flash` (`{"firmware":"fw.hex","port":"/dev/ttyACM0"}`) are hardware
operations. An agent always gets `pending`: tell the owner exactly which port and
file, and wait. Never use `"simulated": true` to reach a device. `avr.flash`
replaces the program on the board, which cannot be brought back. Neither has been
tried on a real board yet; say that too.

## When it fails

- `does not fit in the RAM` or `flash`: move constant data to `PROGMEM`,
  shrink buffers, or choose a larger processor.
- `crashed the simulated processor`: a jump through a bad pointer or a stack
  that ran into data. The log has the address.
- `nothing was printed on the serial port` (warning): check that the
  transmitter is enabled, the `uart` number, and that `duration` is long enough.
- `there is no port ...`: the message lists the connected ones.
