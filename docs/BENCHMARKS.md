# Measurements

Measured on 1 January 2027 on one cloud machine: Ubuntu 24.04, 4 virtual
cores, no GPU, Xvfb at 1360x880, root. **Nothing here was measured on real
desktop hardware or a real phone.** Treat the figures as a comparison between
two programs on the same machine, not as what you will see.

## The app on the desktop: old Electron against the new window

The finished programs, each showing its own home screen. Five cold and seven
warm starts each, in shuffled order; median, with the range.

| | Old (Electron 33) | New (window and server) |
| --- | ---: | ---: |
| First content, cold cache | 621 ms (611 to 708) | 536 ms (511 to 599) |
| First content, warm | 460 ms (395 to 665) | 313 ms (284 to 526) |
| Screen settled, cold | 685 ms (675 to 760) | 560 ms (538 to 641) |
| Screen settled, warm | 515 ms (446 to 733) | 338 ms (298 to 567) |
| Memory, proportional (PSS) | 286 MB | 247 MB |
| Memory, private | 151 MB | 165 MB |
| Processes | 6 | 4 |
| Idle CPU, share of one core | 0.0 % | 0.4 % |

- The new app is a little faster to start and uses about 14 % less memory by
  PSS. **By private memory it uses more**, 165 MB against 151 MB.
- The two home screens differ: the old one shows a physics form, the new one a
  list of projects and examples. This compares the programs as a person meets
  them, not the same page.
- "First content" is the first moment the framebuffer holds text. "Settled" is
  the last change before 1.5 s of stillness. Caches were dropped for cold
  starts; the host may still have cached the virtual disk.
- Reproduce with `scripts/bench_window.py`, giving it both programs. The old
  app is the `master` branch, built with its own `npm run build`.

## Size

| | Old | New |
| --- | ---: | ---: |
| Program | 278 MB, Electron and app files | 14.6 MB with window, 14.5 MB headless |
| Extra system libraries on a desktop without WebKitGTK | 45 MB | about 220 MB, of which WebKit is about 127 MB |
| JavaScript of the interface | 2,222 KB | 318 KB, 100 KB compressed |

The system library figures are from the earlier comparison of shells below. A
desktop that already has WebKitGTK 4.1 adds only the program. Solvers are
separate installs in both versions.

## The headless server

| | |
| --- | --- |
| Start to answering requests | 24 to 37 ms over five starts |
| Resident memory, idle | 19 MB |
| CPU, idle for 30 s | none recorded |
| Needs GUI libraries | no; the binary is statically linked |

The old version had no server mode.

## Phone

A 390 px wide emulated phone in headless Chromium, over loopback. Bytes on the
wire, including the data the page asks for.

| | |
| --- | ---: |
| First visit, project list | 129 KB |
| Later visit | 29 KB |
| Opening a run with two plots | 109 KB |

The old version had no phone or browser interface. Sol's own framing and
encryption add to these figures and were not measured.

## Jobs

One ngspice study on the RLC example, from the request until the finished run
is returned, 15 times: median 91 ms (79 to 146 ms). This includes starting the
sandbox and the solver and writing the run record. The old version's job times
could not be measured the same way, so there is no comparison.

## Choosing the window shell

Measured on 31 December 2026 with the same small test page in each shell, before
the app was built. Medians of 7 cold and 9 warm starts.

| | Electron | Wails v2 | Own WebKitGTK window | Tauri v2 |
| --- | ---: | ---: | ---: | ---: |
| Payload | 274.7 MB | 9.1 MB | 6.0 MB | 3.6 MB |
| Start, cold | 567 ms | 476 ms | 431 ms | 955 ms |
| Start, warm | 304 ms | 233 ms | 238 ms | 726 ms |
| Idle PSS | 266 MB | 217 MB | 213 MB | 203 MB |
| Idle private memory | 137 MB | 137 MB | 139 MB | 129 MB |

With OpenGL emulated in software, all three WebKit shells used more memory than
Electron (about 350 MB PSS), so a machine without a working GPU driver is the
bad case. The window uses OpenGL only when `/dev/dri/renderD*` exists;
`CRIMSON_GPU=0` or `1` overrides that. Tauri's later start was a fixed wait of
about half a second in this setup.
