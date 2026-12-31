import numpy as np
from scipy import signal

import sampled
from crimson_out import axis, line, main, write_csv


def design(p, fs):
    kind, band, order = p["family"], p["band"], p["order"]
    f1, f2 = p["cutoff"], p.get("cutoff2")
    if band in ("bandpass", "bandstop"):
        if not f2 or not f2 > f1:
            raise ValueError("a band filter needs a second cutoff above the first")
        wn = [f1, f2]
    else:
        wn = f1
    if max(np.atleast_1d(wn)) >= fs / 2:
        raise ValueError(f"cutoffs must be below half the sampling rate ({fs / 2:g} Hz)")
    if kind == "fir":
        taps = order + 1
        if band in ("highpass", "bandstop") and taps % 2 == 0:
            taps += 1
        b = signal.firwin(taps, wn, pass_zero=band, fs=fs, window="hamming")
        return None, b
    kinds = {"butterworth": "butter", "chebyshev1": "cheby1", "chebyshev2": "cheby2", "elliptic": "ellip"}
    if order > 20:
        raise ValueError("recursive filters up to order 20 are supported (FIR filters can be longer)")
    if kind == "bessel":
        return signal.bessel(order, wn, btype=band, output="sos", norm="mag", fs=fs), None
    return signal.iirfilter(order, wn, rp=p["ripple"], rs=p["attenuation"], btype=band, ftype=kinds[kind], output="sos", fs=fs), None


def run(p, out):
    name, unit, fs, t, y = sampled.get(p, out)
    sos, b = design(p, fs)

    def gain(f):
        w = np.atleast_1d(np.asarray(f, dtype=float))
        return signal.sosfreqz(sos, w, fs=fs)[1] if b is None else signal.freqz(b, 1, w, fs=fs)[1]

    if b is None:
        z, q, _ = signal.sos2zpk(sos)
        radius = np.abs(q).max()
        out.metric("max_pole_radius", radius, "", "largest pole radius; below 1 means stable")
        if radius >= 1:
            raise ValueError("this filter is not stable in double precision; lower the order or raise the cutoff")
        out.table("Second-order sections", ["b0", "b1", "b2", "a0", "a1", "a2"], sos.tolist())
        write_csv("sections.csv", ["b0", "b1", "b2", "a0", "a1", "a2"], list(sos.T))
        settle = int(np.ceil(np.log(1e-3) / np.log(max(radius, 1e-6))))
    else:
        out.metric("taps", len(b), "", "filter length")
        write_csv("taps.csv", ["b"], [b])
        settle = len(b)
    lo = max(min(p["cutoff"] / 100, fs / 2000), fs * 1e-7)
    f = np.unique(np.concatenate([np.geomspace(lo, fs / 2 * 0.99999, 3000), np.linspace(p["cutoff"] * 0.5, min(2 * p["cutoff"], fs / 2 * 0.99999), 500)]))
    h = gain(f)
    passes = 2 if p["zero_phase"] else 1
    db = passes * 20 * np.log10(np.maximum(np.abs(h), 1e-15))
    phase = np.zeros(len(f)) if passes == 2 else np.degrees(np.unwrap(np.angle(h)))
    out.plot("Filter response", axis("frequency", "Hz", log=True), axis("gain", "dB"), [line("gain", f, db), line("phase", f, phase, axis="y2", unit="deg")], y2=axis("phase", "deg"))
    for key, v in (("cutoff", p["cutoff"]), ("cutoff2", p.get("cutoff2") if p["band"].startswith("band") else None), ("check", p.get("check_frequency"))):
        if v:
            if v > fs / 2:
                raise ValueError(f"{v:g} Hz is above half the sampling rate")
            out.metric(f"gain_at_{key}_db", passes * 20 * np.log10(max(abs(gain(v)[0]), 1e-15)), "", f"filter gain in dB at {v:g} Hz")
    if p["zero_phase"]:
        pad = min(len(y) - 1, max(3 * settle, 30))
        r = signal.sosfiltfilt(sos, y, padlen=pad) if b is None else signal.filtfilt(b, 1, y, padlen=min(len(y) - 1, 3 * len(b)))
        out.assume("Filtered forwards and backwards: no phase shift, twice the attenuation, not possible in real time.")
    elif b is None:
        r, _ = signal.sosfilt(sos, y, zi=signal.sosfilt_zi(sos) * y[0])
        out.assume("The filter starts as if the first sample had lasted forever.")
    else:
        r, _ = signal.lfilter(b, 1, y, zi=signal.lfilter_zi(b, 1) * y[0])
    out.metric("sampling_rate", fs, "Hz", "sampling rate of the signal")
    out.metric("samples", len(y), "", "samples filtered")
    out.metric("settling_samples", settle, "", "samples until the start-up effect has decayed to about 0.1 %")
    if settle > len(y) / 2:
        out.warn("the filter takes longer to settle than half the record, so much of the output is start-up effect")
    out.metric("rms_before", np.sqrt(np.mean(y ** 2)), unit, "root mean square of the input")
    out.metric("rms_after", np.sqrt(np.mean(r ** 2)), unit, "root mean square of the output")
    out.plot("Signal before and after", axis("time", "s"), axis(name, unit), [line("before", t, y), line("after", t, r)])
    write_csv("filtered.csv", ["time [s]", f"{name} [{unit}]" if unit else name, "filtered" + (f" [{unit}]" if unit else "")], [t, y, r])


if __name__ == "__main__":
    main(run)
