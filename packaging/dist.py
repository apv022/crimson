#!/usr/bin/env python3
"""Puts a distribution together from built parts.

  python3 -I packaging/dist.py VERSION PROGRAMS PACKS OUT

PROGRAMS holds crimson and crimson-desktop, PACKS the .pack files. Writes
OUT/crimson-VERSION-linux-amd64/, the same as a .tar and the .tar's hash. The
same parts give the same bytes. The folder is also a Sol app folder.
"""
import hashlib, io, json, os, shutil, subprocess, sys, tarfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
EPOCH = 1767225600


def sha(path):
    with open(path, "rb") as f: return hashlib.file_digest(f, "sha256").hexdigest()


def main(version, programs, packs, out):
    known = json.loads((ROOT / "internal/packs/known.json").read_text())
    name = f"crimson-{version}-linux-amd64"
    d = Path(out) / name
    shutil.rmtree(d, ignore_errors=True); (d / "packs").mkdir(parents=True)
    subprocess.run([str(Path(programs) / "crimson"), "sol-install", str(d)], check=True, stdout=subprocess.DEVNULL)  # app.json, icon.svg and crimson
    shutil.copy(Path(programs) / "crimson-desktop", d)
    for n, k in sorted(known.items()):
        src = Path(packs) / k["file"]
        if not src.exists(): sys.exit(f"{src} is missing: build the packs first")
        if sha(src) != k["sha256"]: sys.exit(f"{src} is not the pack that Crimson was built with: build Crimson after the packs")
        try: os.link(src, d / "packs" / k["file"])
        except OSError: shutil.copy(src, d / "packs")
    for f in ("LICENSE", "THIRD-PARTY-NOTICES.md"): shutil.copy(ROOT / f, d)
    shutil.copy(ROOT / "docs/PACKS-SBOM.md", d / "PROVENANCE.md")
    for f in ("install.sh", "uninstall.sh"): shutil.copy(ROOT / "packaging/dist" / f, d)
    size = sum(k["unpacked"] for k in known.values())
    order = sorted(known, key=lambda n: (n != "core", n))
    table = "".join(f"  {n:<10} {known[n]['packed'] / 1e6:5.0f} MB, {known[n]['unpacked'] / 1e6:5.0f} MB installed  {known[n]['title']}{' (needs ' + ', '.join(known[n]['requires']) + ')' if known[n]['requires'] else ''}\n" for n in order)
    text = (ROOT / "packaging/dist/README.txt").read_text().replace("@VERSION@", version).replace("@DISK@", f"{size * 1.06 / 1e9:.1f} GB").replace("@PACKS@\n", table + "\n")
    (d / "README.txt").write_text(text)
    for f in d.rglob("*"):
        if f.is_file() and not f.name.endswith(".pack"): f.chmod(0o755 if f.suffix == ".sh" or f.name in ("crimson", "crimson-desktop") else 0o644)
    files = sorted(str(f.relative_to(d)) for f in d.rglob("*") if f.is_file())
    (d / "SHA256SUMS").write_text("".join(f"{sha(d / f)}  {f}\n" for f in files))
    files = sorted([*files, "SHA256SUMS"])
    tar = Path(out) / (name + ".tar")
    with tarfile.open(tar, "w", format=tarfile.USTAR_FORMAT) as t:  # the packs are compressed already
        for f in files:
            i = tarfile.TarInfo(f"{name}/{f}"); i.size, i.mtime, i.mode = (d / f).stat().st_size, EPOCH, (d / f).stat().st_mode & 0o755 | 0o644
            with open(d / f, "rb") as r: t.addfile(i, r)
    (Path(out) / (name + ".tar.sha256")).write_text(f"{sha(tar)}  {tar.name}\n")
    print(f"{tar} ({tar.stat().st_size / 1e6:.0f} MB)")


if __name__ == "__main__":
    if len(sys.argv) != 5: sys.exit(__doc__)
    main(*sys.argv[1:])
