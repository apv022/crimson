# Simulated serial sensor

Firmware for a temperature sensor on an Arduino Uno. avr-gcc compiles it, simavr
runs it on a simulated ATmega328P, and Crimson records what the board prints on
its serial port. No hardware is involved.

- `firmware/sensor.c`: reads a TMP36 on analog pin 0 ten times a second, prints
  `temp=25.02degC`, and toggles the LED on pin B5.
- `studies/sensor.json`: gives the pin 0.75 V plus a 50 mV sine at 0.5 Hz, asks
  the board for its version, and checks the answers.
- `studies/firmware-size.json`: compiles at four optimization levels and checks
  that flash and RAM stay under half full.

```sh
crimson new sensor --example serial
crimson run sensor -p sensor
crimson run firmware-size -p sensor
```

## Reference values

| Metric | Reference | Derivation | Measured |
| --- | --- | --- | --- |
| `temp_mean` | 25 °C ± 0.2 | TMP36: (0.75 V − 0.5 V) / 10 mV/°C; the sine averages out over five periods | 24.87 |
| `temp_max` | 30 °C ± 0.2 | (0.80 V − 0.5 V) / 10 mV/°C | 29.92 |
| `temp_min` | 20 °C ± 0.2 | (0.70 V − 0.5 V) / 10 mV/°C | 19.93 |
| `temp_period` | 100 ms ± 0.1 % | 64 · 25000 cycles at 16 MHz | 100.00 ms |
| `pin_b5_frequency` | 5 Hz ± 0.1 % | one change per reading | 5.0000 Hz |

The tolerance is two steps of the converter: 1.1 V / 1024 = 1.07 mV = 0.107 °C
each. The mean is expected to be low by about 0.13 °C: the converter rounds
down (half a step), and simavr scales by 1023 instead of 1024 (0.7 step here).

## Known limits

The sensor is its nominal voltage, without noise, lag or tolerance. The serial
line is ideal, so the 2.1 % baud rate error of this setting does not show. The
firmware was never run on a real board.
