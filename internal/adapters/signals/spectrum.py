import numpy as np
from scipy import optimize, signal

import sampled
from crimson_out import axis, line, main, write_csv


def run(p, out):
    name, unit, fs, t, y = sampled.get(p, out)
    n = len(y)
    mean = y.mean()
    out.metric("mean", mean, unit, "mean of the signal")
    out.metric("rms", np.sqrt(np.mean(y ** 2)), unit, "root mean square, mean included")
    x = signal.detrend(y, type={"mean": "constant", "line": "linear"}[p["remove"]]) if p["remove"] != "nothing" else y.copy()
    win = signal.get_window({"rectangular": "boxcar", "blackman-harris": "blackmanharris", "flat-top": "flattop"}.get(p["window"], p["window"]), n)
    X = np.fft.rfft(x * win)
    f = np.fft.rfftfreq(n, 1 / fs)
    amp = np.abs(X) / win.sum()
    amp[1:] *= 2
    if n % 2 == 0:
        amp[-1] /= 2
    out.metric("sampling_rate", fs, "Hz", "sampling rate")
    out.metric("samples", n, "", "samples")
    out.metric("resolution", fs / n, "Hz", "spacing of the frequency lines")
    top = p.get("highest") or fs / 2
    shown = f <= top
    out.plot("Amplitude spectrum", axis("frequency", "Hz"), axis("amplitude", unit, log=p["log"]), [line("amplitude", f[shown], np.maximum(amp[shown], 1e-300) if p["log"] else amp[shown])])
    write_csv("spectrum.csv", ["frequency [Hz]", "amplitude" + (f" [{unit}]" if unit else "")], [f, amp])

    index = np.arange(n) - (n - 1) / 2

    def shape(x):
        """Size of the window's spectrum x lines from its centre."""
        return abs(np.sum(win * np.cos(2 * np.pi * x * index / n)))

    def refine(k):
        """Frequency and amplitude between lines: the offset at which the
        window's own spectrum has the ratio of the two neighbours; rectangular
        windows keep the line itself."""
        if not 0 < k < len(amp) - 1 or min(amp[k - 1:k + 2]) <= 1e-9 * amp[k] or p["window"] == "rectangular":
            return f[k], amp[k]
        want = np.log(amp[k + 1] / amp[k - 1])

        def off(d):
            return np.log(shape(1 - d) / shape(-1 - d)) - want
        if off(-0.6) * off(0.6) >= 0:
            return f[k], amp[k]
        d = optimize.brentq(off, -0.6, 0.6)
        return f[k] + d * fs / n, float(amp[k] * shape(0) / shape(d))

    lines, _ = signal.find_peaks(np.concatenate([[0], amp[1:], [0]]))
    lines = [k for k in lines if 0 < k < len(amp) and f[k] <= top]
    lines.sort(key=lambda k: -amp[k])
    if lines and amp[lines[0]] > 0:
        peaks = [refine(k) for k in lines[:20] if amp[k] > 1e-6 * amp[lines[0]]]
        out.table("Largest peaks", [("frequency", "Hz"), ("amplitude", unit)], [list(q) for q in peaks])
        f0, a0 = peaks[0]
        out.metric("peak_frequency", f0, "Hz", "frequency of the largest line")
        out.metric("peak_amplitude", a0, unit, "amplitude (half of peak to peak) of that line")
        if len(peaks) > 1:
            out.metric("second_frequency", peaks[1][0], "Hz", "frequency of the second largest line")
            out.metric("second_amplitude", peaks[1][1], unit, "amplitude of that line")
        harmonics = []
        for m in range(2, 11):
            k = int(round(m * f0 * n / fs))
            if k + 3 >= len(amp):
                break
            j = k - 2 + int(np.argmax(amp[k - 2:k + 3]))
            harmonics.append(refine(j)[1])
        if harmonics:
            out.metric("thd", 100 * np.sqrt(np.sum(np.square(harmonics))) / a0, "%", f"total harmonic distortion of the largest line, harmonics 2 to {len(harmonics) + 1}")
    else:
        out.warn("the signal has no peak in its spectrum")
    seg = min(n, max(8, int(p["segment"] or max(256, n // 8))))
    fw, S = signal.welch(y, fs, window="hann", nperseg=seg, detrend="constant" if p["remove"] != "nothing" else False)
    unit2 = f"({unit})^2/Hz" if unit else "1/Hz"
    ok = (fw > 0) & (fw <= top)
    out.plot("Power spectral density (Welch)", axis("frequency", "Hz", log=True), axis("density", unit2, log=True), [line("density", fw[ok], np.maximum(S[ok], 1e-300))])
    out.metric("rms_from_density", np.sqrt(np.sum((S[1:] + S[:-1]) * np.diff(fw)) / 2), unit, "root mean square recovered from the density; close to the RMS without the mean when the density is resolved")
    out.plot("Signal", axis("time", "s"), axis(name, unit), [line(name, t, y)])
    if 0.5 * fs < 5 * (lines and f[lines[0]] or 0):
        out.warn("the largest line is close to half the sampling rate; it may be an alias of a higher frequency")


if __name__ == "__main__":
    main(run)
