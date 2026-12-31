# Embedded

Compiles firmware for AVR microcontrollers, runs it on a simulated board, and,
with the owner's approval, records from and writes to a real one.

## Operations

| Operation | What it does | Risk | Needs |
| --- | --- | --- | --- |
| `avr.build` | Compiles a folder of C, C++ and assembly with avr-gcc to ELF and Intel HEX; flash and RAM use | code | avr-gcc, avr-libc |
| `avr.simulate` | Runs a folder or an ELF file in simavr | code | also simavr with headers, GCC |
| `arduino.build` | Compiles a sketch with Arduino CLI and an installed core | code | arduino-cli |
| `serial.monitor` | Records a serial port | hardware | a device |
| `avr.flash` | Writes a HEX file through a serial bootloader and verifies it | hardware | avrdude, a device |

### Simulated board

Crimson compiles a small program (`sim/board.c`) against the installed simavr
library. It runs the firmware as fast as the computer can and stops at an exact
simulated time, or when the firmware sleeps with interrupts off (`cli();
sleep_cpu();`), which is how firmware says it has finished.

- Each byte on the chosen UART is recorded with its simulated time.
- `analog` puts a voltage on ADC channels: offset + amplitude · sin(2π·f·t).
- `pins` records output pins, with frequency and duty cycle.
- `input` sends text to the UART.
- Lines such as `temp=21.5degC, volts=3.3V` become signals with a plot and the
  metrics `temp_mean`, `_min`, `_max`, `_last`, `_samples` and `_period`. So do
  bare numbers in columns, named by a header line if there is one. At most 12.

### Real devices

`serial.monitor` opens only names like `/dev/ttyACM0`, `/dev/ttyUSB0` and
`/dev/serial/by-id/...`, 8N1 without flow control, and puts the port's settings
back. Opening the port restarts many Arduino boards. `avr.flash` uses AVRDUDE
with the bootloader protocols `arduino`, `wiring` and `avr109` only. It checks
the HEX file first, never overrides a signature mismatch, and cannot reach
fuses, lock bits or the bootloader. The old program is lost.

`"simulated": true` accepts a pseudo-terminal (`/dev/pts/N`) instead, for
simulators and tests.

### Arduino CLI

Crimson never downloads a core or library. It uses the cores in
`~/.arduino15` if there are any, and otherwise, for `arduino:avr`, the one of
the Debian and Ubuntu package `arduino-core-avr` with `arduino-ctags`. If there
is none, the run fails with the command to install it.

## Limits

- Only AVR. No ARM, ESP32 or RISC-V compilers or simulators.
- simavr models the chip, not a board: no displays, motors, buses with other
  devices, brown-out or power use. A wrong baud rate does not garble the text.
- The converter has 10 ideal bits. simavr scales by 1023 where the data sheet
  has 1024, which can lower a result by one step.
- Voltages are rounded to 1 mV and are only constants and sines.
- RAM figures leave out the stack and the heap.
- **No real device was ever used in development.** `serial.monitor` was tested with a
  pseudo-terminal, and `avr.flash` with the real AVRDUDE talking to a simulated
  bootloader (`arduino` protocol; `wiring` and `avr109` were not run). Baud
  rates, USB adapters, resets on opening and by-id names are untested.
- Serial ports are supported on Linux only.

## Versions tested

Ubuntu 24.04 on x86-64: avr-gcc 7.3.0, avr-libc 2.0.0, simavr 1.6, GCC 13.3.0,
AVRDUDE 7.1, arduino-cli 1.6.1 (built from its Go module, so it reports
0.0.0-git) with arduino-core-avr 1.8.6 and arduino-ctags 5.8. Cores installed by
Arduino CLI itself were not tested: their downloads were refused on the test
machine. Arch was not tested; its avr-gcc is much newer.

## Install

Ubuntu, Debian: `gcc-avr avr-libc binutils-avr simavr libsimavr-dev gcc avrdude`,
and for sketches `arduino-core-avr arduino-ctags` plus
[Arduino CLI](https://docs.arduino.cc/arduino-cli/installation/).
Arch: `avr-gcc avr-libc avr-binutils gcc avrdude arduino-cli`; simavr is not in
the official repositories.

Serial ports need membership of the group `dialout` (Ubuntu, Debian) or `uucp`
(Arch).

Licences: avr-gcc GPL-3.0 with the runtime exception; avr-libc modified BSD;
simavr GPL-3.0 (`board.c` is compiled against it on the user's machine);
AVRDUDE GPL-2.0; Arduino CLI GPL-3.0; the AVR core LGPL-2.1.

## Upstream documentation

- avr-libc: https://avrdudes.github.io/avr-libc/
- simavr: https://github.com/buserror/simavr
- AVRDUDE: https://avrdudes.github.io/avrdude/
- Arduino CLI: https://docs.arduino.cc/arduino-cli/
- TMP36 (example): https://www.analog.com/en/products/tmp36.html
