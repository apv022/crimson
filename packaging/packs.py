#!/usr/bin/env python3
"""Builds Crimson's solver packs from pinned upstream packages.

  python3 -I packaging/packs.py lock               resolve recipe.toml into lock.json (needs the network)
  python3 -I packaging/packs.py fetch              download what lock.json names and check every hash
  python3 -I packaging/packs.py build OUT [PACK..] write OUT/NAME-VERSION.pack, offline once fetched
  python3 -I packaging/packs.py notices OUT FILE   list the components, licences and sources

Python's standard library only. The other tools (patchelf, zstd) are in the
lock too. Caches and trees go to $CRIMSON_PACKS_WORK, by default
~/.cache/crimson-packs. docs/PACKS.md describes the format and why it looks
like this. The same lock gives the same bytes.
"""
import concurrent.futures, fnmatch, functools, hashlib, io, json, os, re, shutil, struct, subprocess, sys, tarfile, tomllib, urllib.request, zipfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
WORK = Path(os.environ.get("CRIMSON_PACKS_WORK") or Path.home() / ".cache/crimson-packs")
CACHE, TREES = WORK / "cache", WORK / "trees"
# Stands for the folder a pack is unpacked into. Paths inside programs are
# shortened in place, so the real folder must not be longer than this.
PREFIX = "/crimson-pack-prefix" + "_" * 180
CHANNEL = "https://conda.anaconda.org/conda-forge"
EPOCH = 1767225600  # every time in a pack
HOST_LIBS = re.compile(r"(ld-linux-x86-64|libc|libm|libdl|libpthread|librt|libutil|libresolv|libanl|libnsl|libmvec|libthread_db|libBrokenLocale)\.so\.\d+$")


def say(*a): print(*a, file=sys.stderr, flush=True)
def sha(path):
    with open(path, "rb") as f: return hashlib.file_digest(f, "sha256").hexdigest()
def recipe(): return tomllib.loads((HERE / "recipe.toml").read_text())
def lock(): return json.loads((HERE / "lock.json").read_text())


# --- lock -------------------------------------------------------------------

def solve(name, specs, glibc="2.28"):
    """Asks micromamba which conda-forge packages meet specs."""
    mm = os.environ.get("MICROMAMBA") or shutil.which("micromamba") or sys.exit("set MICROMAMBA to a micromamba program")
    env = {**os.environ, "MAMBA_ROOT_PREFIX": str(WORK / "mamba"), "CONDA_OVERRIDE_GLIBC": glibc, "CONDA_OVERRIDE_CUDA": "", "CONDA_OVERRIDE_ARCHSPEC": "x86_64"}
    r = subprocess.run([mm, "create", "--dry-run", "-y", "--json", "--override-channels", "-c", "conda-forge", "-p", str(WORK / "nowhere"), *specs], env=env, capture_output=True, text=True)
    try: links = json.loads(r.stdout)["actions"]["LINK"]
    except (ValueError, KeyError): sys.exit(f"{name}: no solution\n{r.stdout[-3000:]}\n{r.stderr[-3000:]}")
    say(f"{name}: {len(links)} packages, {sum(p['size'] for p in links) / 1e6:.0f} MB")
    return sorted(({"name": p["name"], "version": p["version"], "build": p["build_string"], "url": p["url"], "sha256": p["sha256"], "size": p["size"],
                    "license": p.get("license", ""), "noarch": p.get("noarch", "") or ""} for p in links), key=lambda p: p["name"])


def wheel(name, version, want):
    d = json.load(urllib.request.urlopen(f"https://pypi.org/pypi/{name}/{version}/json"))
    files = [u for u in d["urls"] if re.search(want, u["filename"])]
    if len(files) != 1: sys.exit(f"{name} {version}: {len(files)} wheels match {want}")
    u, info = files[0], d["info"]
    return {"name": name, "version": version, "url": u["url"], "sha256": u["digests"]["sha256"], "size": u["size"], "license": info.get("license_expression") or info.get("license") or "",
            "source": [{"url": s["url"], "sha256": s["digests"]["sha256"]} for s in d["urls"] if s["packagetype"] == "sdist"], "home": (info.get("project_urls") or {}).get("Source", "") or info.get("home_page") or ""}


def archive(name, a):
    """A release archive, by its address."""
    tmp = WORK / "archive.tmp"; WORK.mkdir(parents=True, exist_ok=True)
    with urllib.request.urlopen(a["url"]) as r, open(tmp, "wb") as f: shutil.copyfileobj(r, f)
    p = {"name": name, "version": a["version"], "url": a["url"], "sha256": sha(tmp), "size": tmp.stat().st_size, "license": a["license"], "home": a["home"], "source": [{"url": a.get("source", a["url"])}]}
    cached(p).parent.mkdir(parents=True, exist_ok=True); tmp.rename(cached(p))
    return p


def apt(suite):
    """An apt configuration of its own, so that the lock does not depend on this computer."""
    root = WORK / "apt"
    for d in ("lists/partial", "cache/archives/partial"): (root / d).mkdir(parents=True, exist_ok=True)
    (root / "status").touch()
    line = f"[signed-by=/usr/share/keyrings/ubuntu-archive-keyring.gpg] http://archive.ubuntu.com/ubuntu {suite} main universe\n"
    (root / "sources.list").write_text("deb " + line + "deb-src " + line)
    (root / "apt.conf").write_text(f'Dir::Etc::sourcelist "{root}/sources.list"; Dir::Etc::sourceparts "-"; Dir::State::lists "{root}/lists"; Dir::State::status "{root}/status";\n'
                                   f'Dir::Cache "{root}/cache"; APT::Architecture "amd64"; APT::Architectures "amd64"; APT::Install-Recommends "false";\n')
    env = {**os.environ, "APT_CONFIG": str(root / "apt.conf")}
    subprocess.run(["apt-get", "-q", "update"], env=env, check=True, stdout=subprocess.DEVNULL)
    return lambda *a: subprocess.run(a, env=env, check=True, capture_output=True, text=True).stdout


def debs(suite, packages):
    run = apt(suite)
    names = re.findall(r"^Inst (\S+) \((\S+)", run("apt-get", "install", "-s", *packages), re.M)
    fields = {}
    for block in run("apt-cache", "show", *[f"{n}={v}" for n, v in names]).split("\n\n"):
        f = dict(re.findall(r"^([A-Za-z0-9-]+): (.*)$", block, re.M))
        if f: fields[f["Package"], f["Version"]] = f
    out = []
    for n, v in sorted(names):
        f = fields[n, v]
        src, _, sv = f.get("Source", n).partition(" ")
        out.append({"name": n, "version": v, "url": "http://archive.ubuntu.com/ubuntu/" + f["Filename"], "sha256": f["SHA256"], "size": int(f["Size"]), "src": src, "src_version": sv.strip("()") or v, "home": f.get("Homepage", "")})
    sources = {}
    def find(s):
        r = run("apt-get", "source", "--print-uris", "--only-source", f"{s[0]}={s[1]}")
        return s, [{"url": u, a.lower(): h} for u, a, h in re.findall(r"^'([^']+)' \S+ \d+ (SHA256|SHA512):(\S+)", r, re.M)]
    with concurrent.futures.ThreadPoolExecutor(4) as ex:
        for s, files in ex.map(find, sorted({(p["src"], p["src_version"]) for p in out})): sources[s] = files
    for p in out: p["source"] = sources[p["src"], p["src_version"]]
    say(f"{suite}: {len(out)} packages, {sum(p['size'] for p in out) / 1e6:.0f} MB")
    return out


def cmd_lock(only):
    r, old = recipe(), lock() if (HERE / "lock.json").exists() else {}
    out = {k: dict(old.get(k, {})) for k in ("conda", "wheels", "archives", "debs")}
    for name, specs in r["conda"].items():
        if not only or name in only: out["conda"][name] = solve(name, specs, r.get("glibc", {}).get(name, "2.28"))
    for name, w in r.get("wheels", {}).items():
        if not only or name in only: out["wheels"][name] = wheel(name, w["version"], w["file"])
    for name, a in r.get("archives", {}).items():
        if not only or name in only: out["archives"][name] = archive(name, a)
    for name, d in r.get("debs", {}).items():
        if not only or name in only: out["debs"][name] = debs(d["suite"], d["packages"])
    (HERE / "lock.json").write_text(json.dumps(out, indent=1, sort_keys=True) + "\n")


# --- fetch ------------------------------------------------------------------

def cached(p): return CACHE / p["sha256"][:2] / (p["sha256"] + "-" + os.path.basename(p["url"]))


def fetch(p):
    path = cached(p)
    if path.exists(): return path
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_name(path.name + f".part{os.getpid()}")
    for attempt in range(4):
        try:
            with urllib.request.urlopen(p["url"], timeout=60) as r, open(tmp, "wb") as f: shutil.copyfileobj(r, f, 1 << 20)
            break
        except OSError as e:
            if attempt == 3: sys.exit(f"{p['url']}: {e}")
    if sha(tmp) != p["sha256"]: tmp.unlink(); sys.exit(f"{p['url']}: the download does not match its hash in lock.json")
    tmp.rename(path)
    return path


def everything(l): return [*(p for e in l["conda"].values() for p in e), *l["wheels"].values(), *l["archives"].values(), *(p for e in l["debs"].values() for p in e)]


def cmd_fetch(_):
    items = {p["sha256"]: p for p in everything(lock())}
    with concurrent.futures.ThreadPoolExecutor(6) as ex: list(ex.map(fetch, items.values()))
    say(f"{len(items)} files, {sum(p['size'] for p in items.values()) / 1e6:.0f} MB, all with the right hash")


# --- unpacking upstream packages ----------------------------------------------

def run(*a, **k): return subprocess.run([str(x) for x in a], check=True, **k)


def safe(name):
    parts = Path(name).parts
    return not os.path.isabs(name) and ".." not in parts


def untar(stream, dest, mode):
    with tarfile.open(fileobj=stream, mode=mode) as t:
        t.extractall(dest, filter=lambda m, d: m if safe(m.name) and (m.isfile() or m.issym() or m.islnk() or m.isdir()) else None)


def zstd(): return tool("zstd")


@functools.lru_cache(None)
def tool(name):
    """A build tool from the lock, linked into a tree of its own."""
    root = TREES / "tools"
    if not (root / ".done").exists():
        shutil.rmtree(root, ignore_errors=True)
        for p in lock()["conda"]["tools"]:
            src = fetch(p)
            tmp = root / ".x"; tmp.mkdir(parents=True)
            with zipfile.ZipFile(src) as z:
                n = next(n for n in z.namelist() if n.startswith("pkg-"))
                (root / ".p").write_bytes(z.read(n))
            run("zstd" if shutil.which("zstd") else sys.exit("building needs a zstd program for the first unpacking"), "-dqf", root / ".p", "-o", root / ".t")
            with open(root / ".t", "rb") as f: untar(f, root, "r:")
            shutil.rmtree(tmp)
        for f in (".p", ".t"): (root / f).unlink(missing_ok=True)
        (root / ".done").touch()
    return root / "bin" / name


def unpack_conda(p):
    """Unpacks a conda package once; returns its folder, with the metadata in info/."""
    d = WORK / "unpacked" / p["sha256"]
    if d.exists(): return d
    tmp = d.with_name(d.name + f".tmp{os.getpid()}"); shutil.rmtree(tmp, ignore_errors=True); tmp.mkdir(parents=True)
    src = fetch(p)
    if src.name.endswith(".tar.bz2"):
        with open(src, "rb") as f: untar(f, tmp, "r:bz2")
    else:
        with zipfile.ZipFile(src) as z:
            for n in z.namelist():
                if n.endswith(".tar.zst"):
                    q = subprocess.Popen([zstd(), "-dqc"], stdin=subprocess.PIPE, stdout=subprocess.PIPE)
                    data = z.read(n)
                    with concurrent.futures.ThreadPoolExecutor(1) as ex:
                        w = ex.submit(lambda: (q.stdin.write(data), q.stdin.close()))
                        untar(q.stdout, tmp, "r|"); q.stdout.read(); w.result()
                    if q.wait(): sys.exit(f"{src.name}: cannot unpack")
    tmp.rename(d)
    return d


class Tree:
    """A folder of files from several upstream packages, and who each came from."""

    def __init__(self, name):
        self.name, self.root, self.owner, self.parts = name, TREES / name, {}, {}
        self.also = {}  # files that several packages bring: all of them
        shutil.rmtree(self.root, ignore_errors=True); self.root.mkdir(parents=True)

    def put(self, src, rel, part, rewrite=None):
        """Adds one file or link; rewrite is (old prefix, is text)."""
        dst = self.root / rel
        dst.parent.mkdir(parents=True, exist_ok=True)
        if os.path.lexists(dst): dst.unlink()
        if src.is_symlink(): os.symlink(os.readlink(src), dst)
        elif rewrite:
            data = replace(src.read_bytes(), rewrite[0].encode(), PREFIX.encode(), rewrite[1])
            dst.write_bytes(data); dst.chmod(src.stat().st_mode & 0o777)
        else:
            try: os.link(src, dst)
            except OSError: shutil.copy2(src, dst)
        if rel in self.owner: self.also.setdefault(rel, {self.owner[rel]}).add(part)
        self.owner[rel] = part

    def write(self, rel, data, part, mode=0o644):
        dst = self.root / rel
        dst.parent.mkdir(parents=True, exist_ok=True)
        if os.path.lexists(dst): dst.unlink()
        dst.write_bytes(data); dst.chmod(mode)
        self.owner[rel] = part


def replace(data, old, new, text):
    """Puts another prefix into a file. In a program the C string that holds it
    keeps its length, filled up with zeros."""
    if text or old not in data:
        return data.replace(old, new)
    def one(m):
        s = m.group(0)
        t = s.replace(old, new)
        return t + b"\0" * (len(s) - len(t)) if len(t) <= len(s) else sys.exit(f"a path of {len(s)} bytes does not fit the new prefix")
    return re.sub(re.escape(old) + rb"[^\0]*", one, data)


def link_conda(tree, packages):
    """What conda does when it installs, without running anything."""
    py = next((p["version"].rsplit(".", 1)[0] for p in packages if p["name"] == "python"), None)
    site = f"lib/python{py}/site-packages"
    for p in packages:
        d = unpack_conda(p)
        meta = json.loads((d / "info/paths.json").read_text())["paths"]
        for m in meta:
            rel, src = m["_path"], d / m["_path"]
            if not os.path.lexists(src): continue
            to = rel
            if p["noarch"] == "python":
                if rel.startswith("site-packages/"): to = site + rel[len("site-packages"):]
                elif rel.startswith("python-scripts/"): to = "bin" + rel[len("python-scripts"):]
            # Files with a build path that the package does not declare are left alone:
            # compilers find their parts from where they are, and a changed path
            # of another length would confuse them.
            if not src.is_symlink() and m.get("prefix_placeholder"):
                text = m.get("file_mode") == "text"
                tree.put(src, to, p["name"], (m["prefix_placeholder"], text))
                if text: shebang(tree.root / to)
            else: tree.put(src, to, p["name"])
        link = d / "info/link.json"
        for e in (json.loads(link.read_text())["noarch"].get("entry_points", []) if link.exists() and p["noarch"] == "python" else []):
            cmd, mod, fn = re.fullmatch(r"\s*(\S+)\s*=\s*([\w.]+):([\w.]+).*", e).groups()
            tree.write("bin/" + cmd, entry(py, mod, fn), p["name"], 0o755)
        tree.parts[p["name"]] = conda_part(p, d)


def shebang(path):
    """Linux cuts long #! lines: name the interpreter through env, which finds it
    in the pack because Crimson puts the pack's bin first."""
    b = path.read_bytes()
    if b.startswith(b"#!") and PREFIX.encode() in b.split(b"\n", 1)[0]:
        first, rest = b.split(b"\n", 1)
        path.write_bytes(re.sub(rb"^#!\s*\S*/bin/", b"#!/usr/bin/env ", first) + b"\n" + rest)


def entry(py, mod, fn):
    return f"#!/usr/bin/env python{py}\nimport sys\nfrom {mod} import {fn.split('.')[0]}\nif __name__ == '__main__':\n    sys.exit({fn}())\n".encode()


def sources_in(lines):
    """The source: blocks of a recipe, wherever they stand in it."""
    for at, line in enumerate(lines):
        if not (m := re.fullmatch(r"(\s*)(?:- )?source:\s*", line)): continue
        indent, block = len(m.group(1)), []
        for x in lines[at + 1:]:
            depth = len(x) - len(x.lstrip())
            if x.strip() and (depth < indent or depth == indent and not x.lstrip().startswith("-")): break
            block.append(x)
        first = next((x for x in block if x.strip()), "")
        dash = len(first) - len(first.lstrip()) if first.lstrip().startswith("- ") else None
        items = []
        for x in block:
            if not items or dash is not None and x.startswith(" " * dash + "- "): items.append("")
            items[-1] += x + "\n"
        for x in items:
            url = re.search(r"\b(?:url|git|git_url):\s*(?:\n\s*- )?['\"]?([a-z+]+://[^\s'\"]+)", x)
            if not url: continue
            s = {"url": url.group(1)}
            if h := re.search(r"\bsha256:\s*['\"]?([0-9a-f]{64})", x): s["sha256"] = h.group(1)
            elif h := re.search(r"\b(?:rev|git_rev|tag):\s*['\"]?([^\s'\"]+)", x): s["rev"] = h.group(1)
            yield s


# Texts for packages that come without one.
LICENSES = {"libsqlite": ["SQLite-blessing.txt"], "libglu": ["SGI-B-2.0.txt"], "libptscotch": ["CeCILL-C.txt"],
            **{n: ["GPL-3.0.txt"] for n in ("libgcc", "libgomp", "libstdcxx", "libgfortran5", "gcc_impl_linux-64", "libgcc-devel_linux-64", "libsanitizer")}}


def conda_part(p, d):
    """Where a package comes from, from its own metadata."""
    about = json.loads((d / "info/about.json").read_text()) if (d / "info/about.json").exists() else {}
    source = []
    for n in ("rendered_recipe.yaml", "meta.yaml"):
        f = d / "info/recipe" / n
        if not f.exists(): continue
        for item in sources_in(f.read_text(errors="replace").split("\n")):
            if item not in source: source.append(item)
        break
    extra = about.get("extra", {})
    build = f"{extra['remote_url']}/tree/{extra['sha']}" if extra.get("remote_url") and extra.get("sha") else ""
    home = about.get("home") or ""
    return {"name": p["name"], "version": p["version"], "license": p["license"] or about.get("license") or about.get("license_family") or {"libptscotch": "CECILL-C"}.get(p["name"]) or "see the licence text in the pack", "home": home[0] if isinstance(home, list) and home else home or "", "download": p["url"], "sha256": p["sha256"],
            "source": source, "recipe": build, "licenses": sorted(f for w in ("info/licenses", "share/licenses") if (d / w).exists() for f in (d / w).rglob("*") if f.is_file()) + [HERE / "licenses" / t for t in LICENSES.get(p["name"], [])]}


def link_wheel(tree, w, py):
    site = f"lib/python{py}/site-packages/"
    licenses, d = [], WORK / "unpacked" / w["sha256"]
    if not d.exists():
        tmp = d.with_name(d.name + ".tmp"); shutil.rmtree(tmp, ignore_errors=True)
        with zipfile.ZipFile(fetch(w)) as z:
            for i in z.infolist():
                if not safe(i.filename) or i.is_dir(): continue
                f = tmp / i.filename; f.parent.mkdir(parents=True, exist_ok=True); f.write_bytes(z.read(i))
                f.chmod(0o755 if (i.external_attr >> 16) & 0o100 or ".so" in f.name else 0o644)
        tmp.rename(d)
    for f in sorted(d.rglob("*")):
        if f.is_dir(): continue
        rel = str(f.relative_to(d))
        if re.search(r"\.dist-info/.*(LICEN[CS]E|NOTICE|COPYING)", rel, re.I): licenses.append(f)
        tree.put(f, site + rel, w["name"])
    tree.parts[w["name"]] = {"name": w["name"], "version": w["version"], "license": w["license"], "home": w["home"], "download": w["url"], "sha256": w["sha256"], "source": w["source"], "recipe": "", "licenses": licenses}


def link_archive(tree, a, to, drop):
    """A zip archive, unpacked into one folder of the tree."""
    licenses = []
    with zipfile.ZipFile(fetch(a)) as z:
        for i in sorted(z.infolist(), key=lambda i: i.filename):
            if i.is_dir() or not safe(i.filename) or match(i.filename, drop): continue
            tree.write(to + i.filename, z.read(i), a["name"])
            if re.search(r"(^|/)(LICEN[CS]E|COPYING)[^/]*$", i.filename, re.I): licenses.append(tree.root / (to + i.filename))
    tree.parts[a["name"]] = {"name": a["name"], "version": a["version"], "license": a["license"], "home": a["home"], "download": a["url"], "sha256": a["sha256"], "source": a["source"], "recipe": "", "licenses": licenses}


def unpack_deb(p):
    d = WORK / "unpacked" / p["sha256"]
    if not d.exists():
        tmp = d.with_name(d.name + ".tmp"); shutil.rmtree(tmp, ignore_errors=True); tmp.mkdir(parents=True)
        q = subprocess.run(["dpkg-deb", "--fsys-tarfile", str(fetch(p))], check=True, capture_output=True)
        untar(io.BytesIO(q.stdout), tmp, "r:"); tmp.rename(d)
    return d


def link_debs(tree, packages):
    """Debian packages in a tree that brings its own C library: programs name the
    loader in the pack and look for libraries beside themselves."""
    for p in packages:
        d = unpack_deb(p)
        docs = d / "usr/share/doc" / p["name"]
        copyright = docs / "copyright"
        while docs.is_symlink():  # the licence is in the package that this one belongs to
            other = next((q for q in packages if q["name"] == os.path.basename(os.readlink(docs))), None)
            if not other: break
            docs = unpack_deb(other) / "usr/share/doc" / other["name"]; copyright = docs / "copyright"
        for f in sorted(d.rglob("*")):
            if f.is_dir() and not f.is_symlink(): continue
            rel = str(f.relative_to(d))
            rel = re.sub(r"^(bin|sbin|lib|lib64|etc)/", r"usr/\1/", rel)
            if f.is_symlink() and os.readlink(f).startswith("/"):
                target = re.sub(r"^/(bin|sbin|lib|lib64|etc)/", r"/usr/\1/", os.readlink(f))
                dst = tree.root / rel; dst.parent.mkdir(parents=True, exist_ok=True)
                if os.path.lexists(dst): dst.unlink()
                os.symlink(os.path.relpath(target, "/" + os.path.dirname(rel)), dst); tree.owner[rel] = p["name"]
            else: tree.put(f, rel, p["name"])
        tree.parts[p["name"]] = {"name": p["name"], "version": p["version"], "license": deb_license(copyright), "home": p["home"], "download": p["url"], "sha256": p["sha256"], "source": p["source"], "recipe": "",
                                 "licenses": [copyright] if copyright.is_file() else []}


def deb_license(f):
    if not f.is_file(): return "see the licence texts in the pack"
    names = []
    for m in re.findall(r"^License:[ \t]*(\S.*)$", f.read_text(errors="replace"), re.M):
        m = m.strip()
        if m not in names and len(m) < 60: names.append(m)
    if not names: names = sorted(set(re.findall(r"/usr/share/common-licenses/([A-Za-z]+(?:-[0-9.]*[0-9])?)", f.read_text(errors="replace"))))
    return ", ".join(names[:8]) + (", ..." if len(names) > 8 else "") or "its own, see the text in the pack"


# --- what programs need -------------------------------------------------------

def elf(path):
    """(needed libraries, search folders, interpreter) of an ELF file, or None."""
    with open(path, "rb") as f:
        h = f.read(64)
        if h[:6] != b"\x7fELF\x02\x01" or struct.unpack_from("<H", h, 18)[0] != 62: return None
        phoff, phsize, phnum = struct.unpack_from("<Q", h, 32)[0], *struct.unpack_from("<HH", h, 54)
        f.seek(phoff); ph = f.read(phsize * phnum)
        seg = [struct.unpack_from("<IIQQQQQQ", ph, i * phsize) for i in range(phnum)]
        def at(addr):
            for t, _, off, va, _, size, _, _ in seg:
                if t == 1 and va <= addr < va + size: return off + addr - va
        interp, dyn = None, None
        for t, _, off, _, _, size, _, _ in seg:
            if t == 3: f.seek(off); interp = f.read(size).split(b"\0")[0].decode()
            if t == 2: f.seek(off); dyn = f.read(size)
        if dyn is None: return [], [], interp
        tags = [struct.unpack_from("<qQ", dyn, i) for i in range(0, len(dyn) - 15, 16)]
        strtab = at(next((v for t, v in tags if t == 5), 0))
        def text(o):
            f.seek(strtab + o); return f.read(4096).split(b"\0")[0].decode()
        return [text(v) for t, v in tags if t == 1], [x for t, v in tags if t in (15, 29) for x in text(v).split(":") if x], interp


def wanted(path):
    """The symbol versions that an ELF file wants from its libraries."""
    with open(path, "rb") as f:
        h = f.read(64)
        if h[:6] != b"\x7fELF\x02\x01": return []
        shoff, shsize, shnum = struct.unpack_from("<Q", h, 40)[0], *struct.unpack_from("<HH", h, 58)
        f.seek(shoff); sh = f.read(shsize * shnum)
        sec = [struct.unpack_from("<IIQQQQIIQQ", sh, i * shsize) for i in range(shnum if len(sh) == shsize * shnum else 0)]
        out = []
        for s in sec:
            if s[1] != 0x6ffffffe: continue  # SHT_GNU_verneed
            f.seek(s[4]); d = f.read(s[5]); f.seek(sec[s[6]][4]); names = f.read(sec[s[6]][5])
            at = 0
            while True:
                _, count, _, aux, after = struct.unpack_from("<HHIII", d, at)
                a = at + aux
                for _ in range(count):
                    _, _, _, name, step = struct.unpack_from("<IHHII", d, a)
                    out.append(names[name:names.index(b"\0", name)].decode()); a += step
                if not after: break
                at += after
        return out


def closure(tree, start, libdirs, host_ok):
    """Adds the libraries that the programs in start load, and theirs."""
    keep, todo, missing = set(), sorted(start), {}
    def add(rel):
        while rel not in keep:
            p = tree.root / rel
            if p.is_dir() and not p.is_symlink(): return
            keep.add(rel)
            if p.is_symlink():
                rel = os.path.normpath(os.path.join(os.path.dirname(rel), os.readlink(p)))
                if not os.path.lexists(tree.root / rel): return
                continue
            todo.append(rel); return
    for s in start: add(s)
    seen = set()
    while todo:
        rel = todo.pop()
        p = tree.root / rel
        if rel in seen or p.is_symlink() or not p.is_file(): continue
        seen.add(rel)
        info = elf(p)
        if not info: continue
        here = os.path.dirname(rel)
        dirs = [os.path.normpath(d.replace("$ORIGIN", here).replace("${ORIGIN}", here)) for d in info[1]] + [here] + libdirs
        for lib in info[0]:
            for d in dirs:
                if not d.startswith("..") and os.path.lexists(tree.root / d / lib): add(os.path.join(d, lib)); break
            else:
                if not (host_ok and HOST_LIBS.match(lib)): missing.setdefault(lib, rel)
    return keep, missing


# --- packs --------------------------------------------------------------------

def match(rel, globs): return any(fnmatch.fnmatchcase(rel, g) for g in globs)


def select(tree, pack, libdirs, host_ok):
    """The files of a pack: packages kept whole, chosen files, and what they load."""
    drop, whole = pack.get("drop", []), set(pack.get("packages", []))
    for n in whole - set(tree.parts): sys.exit(f"{pack['name']}: no package {n} in the tree {tree.name}")
    for r, several in tree.also.items():
        if tree.owner[r] not in whole and (kept := sorted(several & whole)): tree.owner[r] = kept[0]
    start = {r for r, o in tree.owner.items() if (o in whole or match(r, [*pack.get("files", []), *pack.get("links", {}), *(c["path"] for c in pack.get("program", []))])) and not match(r, drop) or match(r, pack.get("keep", []))}
    for g in pack.get("files", []):
        if not any(fnmatch.fnmatchcase(r, g) for r in start): sys.exit(f"{pack['name']}: nothing matches {g}")
    keep, missing = closure(tree, start, libdirs, host_ok)
    missing = {l: r for l, r in missing.items() if not match(l, pack.get("absent", []))}
    if missing: sys.exit(f"{pack['name']}: libraries that nothing provides: {missing}")
    # A link to something left out would dangle.
    def resolves(r):
        for _ in range(20):
            if not (tree.root / r).is_symlink(): return r in keep
            r = os.path.normpath(os.path.join(os.path.dirname(r), os.readlink(tree.root / r)))
            if r not in keep and not (tree.root / r).is_dir(): return False
            if (tree.root / r).is_dir(): return any(k.startswith(r + "/") for k in keep)
        return False
    return {r for r in keep if not (tree.root / r).is_symlink() or resolves(r)}


LIB = "usr/lib/x86_64-linux-gnu"


def own_libc(tree, rel, conf):
    """Makes a program use the C library and the other libraries of its tree."""
    p = tree.root / rel
    info = elf(p)
    data = p.read_bytes(); mode = p.stat().st_mode & 0o777; p.unlink(); p.write_bytes(data); p.chmod(mode | 0o200)  # not the cached copy
    sub = [os.path.normpath(d.lstrip("/")) for d in info[1] if d.startswith("/usr")]
    dirs = [d for d in info[1] if d.startswith("$ORIGIN")] + ["$ORIGIN/" + os.path.relpath(d, os.path.dirname(rel)) for d in [LIB, *sub, *conf.get("libdirs", [])]]
    a = ["--force-rpath", "--set-rpath", ":".join(dict.fromkeys(dirs))]
    if info[2]: a += ["--set-interpreter", PREFIX + "/usr/lib64/ld-linux-x86-64.so.2"]
    run(tool("patchelf"), *a, p)


def compiled(r, l, trees, tree, c):
    """A small program of Crimson's own, built with the compiler of a pack."""
    if c["compiler"] not in trees: trees[c["compiler"]] = prepare(r, l, c["compiler"])
    cc = trees[c["compiler"]][0].root / "bin/x86_64-conda-linux-gnu-gcc"
    out = tree.root / c["path"]; out.parent.mkdir(parents=True, exist_ok=True); out.unlink(missing_ok=True)
    shutil.copy(HERE / c["source"], WORK / "program.c")
    run(cc, "-O2", "-o", out, "program.c", *[a.replace("{tree}", str(tree.root)) for a in c["args"]], "-Wl,--build-id=none,--allow-shlib-undefined", "-s", cwd=WORK, env={"PATH": "/usr/bin:/bin", "SOURCE_DATE_EPOCH": str(EPOCH), "LC_ALL": "C"})
    tree.owner[c["path"]] = "crimson"
    if tree.name in l["debs"]: own_libc(tree, c["path"], r["debs"][tree.name])


def prepare(r, l, name):
    """Builds the tree a pack is cut from."""
    tree = Tree(name)
    if name in l["debs"]:
        link_debs(tree, l["debs"][name])
        for rel in sorted(tree.owner):
            p = tree.root / rel
            if p.is_symlink() or not p.is_file(): continue
            info = elf(p)
            if not info or rel.startswith("usr/lib/debug") or "ld-linux" in rel or re.search(r"/(libc|libpthread|libdl)\.so\.\d$", rel): continue
            if info[2] is None and not info[0]: continue
            own_libc(tree, rel, r["debs"][name])
        return tree, [LIB, *r["debs"][name].get("libdirs", [])], False
    link_conda(tree, l["conda"][name])
    py = next((p["version"].rsplit(".", 1)[0] for p in l["conda"][name] if p["name"] == "python"), None)
    for w in r.get("extra", {}).get(name, {}).get("wheels", []): link_wheel(tree, l["wheels"][w], py)
    for a in r.get("extra", {}).get(name, {}).get("archives", []): link_archive(tree, l["archives"][a["name"]], a["to"], a.get("drop", []))
    for c in r.get("patch", []):
        if c["tree"] != name: continue
        f = tree.root / c["file"]
        text = f.read_text()
        if text.count(c["old"]) != 1: sys.exit(f"{c['file']}: the text to patch is there {text.count(c['old'])} times")
        tree.write(c["file"], text.replace(c["old"], c["new"]).encode(), tree.owner[c["file"]], f.stat().st_mode & 0o777)
    return tree, ["lib", *r.get("extra", {}).get(name, {}).get("libdirs", [])], True


def bytecode(tree, keep):
    """Compiles Python once, here, because packs are read-only when they run."""
    py = sorted(r for r in keep if r.endswith(".py") and "/python3" in "/" + r and not (tree.root / r).is_symlink())
    exe = next((tree.root / r for r in sorted(tree.owner) if re.fullmatch(r"bin/python3\.\d+", r)), None)
    if not py or not exe: return set()
    code = ("import sys, py_compile, importlib.util as u, concurrent.futures as c\n"
            "def f(p):\n"
            "    try: o = u.cache_from_source(p); py_compile.compile(p, o, dfile=p, doraise=True, invalidation_mode=py_compile.PycInvalidationMode.UNCHECKED_HASH); return o\n"
            "    except Exception: return ''\n"
            "if __name__ == '__main__':\n"
            "    with c.ProcessPoolExecutor() as e: print('\\n'.join(e.map(f, sys.stdin.read().split('\\n'), chunksize=64)))\n")
    script = WORK / "compile.py"; script.write_text(code)
    for r in py:
        for old in (tree.root / r).parent.glob(f"__pycache__/{Path(r).stem}.cpython-*.pyc"): old.unlink()
    out = run(exe, "-I", "-B", script, input="\n".join(py), cwd=tree.root, capture_output=True, text=True, env={"PATH": "/usr/bin:/bin", "PYTHONHASHSEED": "0"}).stdout.split("\n")
    # Marshalled texts carry their length, so a path in them cannot be shortened
    # in place: Python compiles those few files itself.
    made = {o for o in out if o and PREFIX.encode() not in (tree.root / o).read_bytes()}
    for o in made: tree.owner[o] = tree.owner.get(re.sub(r"__pycache__/([^/]+?)\.cpython-\d+\.pyc$", r"\1.py", o), "")
    return made


def octave_packages(tree):
    """Octave finds its add-on packages through a list that it has to write."""
    oct = tree.root / "bin/octave-cli"
    if not oct.exists(): return
    env = {"PATH": f"{tree.root}/bin:/usr/bin:/bin", "HOME": str(WORK / "home"), "OCTAVE_HOME": str(tree.root), "OCTAVE_EXEC_HOME": str(tree.root), "XDG_RUNTIME_DIR": str(WORK), "LC_ALL": "C.UTF-8"}
    (WORK / "home").mkdir(exist_ok=True)
    run(oct, "--norc", "--eval", "pkg rebuild -global", env=env, cwd=WORK, stdout=subprocess.DEVNULL)
    f = next(tree.root.glob("share/octave/site/api-*/octave_packages"))
    data = re.sub(rb"^# Created by .*$", b"# Created for Crimson", f.read_bytes(), count=1, flags=re.M)
    f.write_bytes(replace_octave(data, str(tree.root).encode(), PREFIX.encode()))
    tree.owner[str(f.relative_to(tree.root))] = "octave"


def gtk_caches(tree):
    """GTK reads lists of its plug-ins that are made when it is installed."""
    if not (tree.root / "bin/glib-compile-schemas").exists() or not (tree.root / "bin/gtk-query-immodules-3.0").exists(): return
    root = str(tree.root).encode()
    def made(rel, *cmd):
        out = subprocess.run([str(tree.root / cmd[0]), *map(str, cmd[1:])], check=True, capture_output=True, cwd=WORK, env={"PATH": "/usr/bin:/bin", "LC_ALL": "C"}).stdout
        if rel: tree.write(rel, out.replace(root, PREFIX.encode()), "gtk3")
    made("", "bin/glib-compile-schemas", tree.root / "share/glib-2.0/schemas"); tree.owner["share/glib-2.0/schemas/gschemas.compiled"] = "gtk3"
    made("lib/gdk-pixbuf-2.0/2.10.0/loaders.cache", "bin/gdk-pixbuf-query-loaders", *sorted((tree.root / "lib/gdk-pixbuf-2.0/2.10.0/loaders").glob("*svg*.so")))
    made("lib/gtk-3.0/3.0.0/immodules.cache", "bin/gtk-query-immodules-3.0", *sorted((tree.root / "lib/gtk-3.0/3.0.0/immodules").glob("*.so")))


def replace_octave(data, old, new):
    """Octave's data files give the length of every text."""
    lines = data.split(b"\n")
    for i, x in enumerate(lines):
        if old in x:
            lines[i] = x.replace(old, new)
            if i and (m := re.fullmatch(rb"# length: (\d+)", lines[i - 1])): lines[i - 1] = b"# length: %d" % (int(m.group(1)) + len(lines[i]) - len(x))
    return b"\n".join(lines)


def cmd_build(args):
    out = Path(args[0]); out.mkdir(parents=True, exist_ok=True)
    r, l = recipe(), lock()
    WORK.mkdir(parents=True, exist_ok=True); cmd_fetch(None)
    only, known = set(args[1:]), HERE.parent / "internal/packs/known.json"
    index = json.loads(known.read_text()) if known.exists() else {}
    index = {n: v for n, v in index.items() if n in {p["name"] for p in r["pack"]}}
    shared, trees = {}, {}  # shared: hash -> (pack, path) of files in packs that others may refer to
    for pack in r["pack"]:
        name = pack["name"]
        if only and name not in only:
            if any(name in p.get("requires", []) for p in r["pack"] if p["name"] in only): shared.update({h: (name, f) for h, f in json.loads((WORK / f"shared-{name}.json").read_text()).items()})
            continue
        if pack["tree"] not in trees:
            say("linking", pack["tree"]); trees[pack["tree"]] = prepare(r, l, pack["tree"])
            octave_packages(trees[pack["tree"]][0]); gtk_caches(trees[pack["tree"]][0])
        tree, libdirs, host_ok = trees[pack["tree"]]
        for src, dst in pack.get("copy", {}).items():
            tree.write(dst, (HERE / src).read_bytes(), "crimson", 0o755 if dst.startswith("bin/") else 0o644)
        for rel, target in pack.get("links", {}).items():
            (tree.root / rel).unlink(missing_ok=True); os.symlink(target, tree.root / rel); tree.owner[rel] = tree.owner[os.path.normpath(os.path.join(os.path.dirname(rel), target))]
        for c in pack.get("program", []): compiled(r, l, trees, tree, c)
        keep = select(tree, pack, libdirs, host_ok)
        keep |= bytecode(tree, keep)
        keep.discard("")
        keep = {k for k in keep if not match(k, pack.get("drop_last", []))}
        index[name] = write(out, r, pack, tree, keep, {h: v for h, v in shared.items() if v[0] in pack.get("requires", [])}, shared)
        (WORK / f"shared-{name}.json").write_text(json.dumps({h: v[1] for h, v in shared.items() if v[0] == name}))
        # Crimson installs only the packs that it was built with.
        known.parent.mkdir(parents=True, exist_ok=True)
        known.write_text(json.dumps(index, indent=1, sort_keys=True) + "\n")


def write(out, r, pack, tree, keep, have, shared):
    name, version = pack["name"], str(pack.get("version", r["version"]))
    files, blobs, own, size = [], [], {}, 0
    owners = sorted({tree.owner[k] for k in keep} - {"crimson", ""})
    for o in owners:
        for f in tree.parts[o]["licenses"]:
            rel = f"share/licenses/{o}/{f.name}"
            n = 2
            while rel in keep and (tree.root / rel).read_bytes() != f.read_bytes(): rel = f"share/licenses/{o}/{n}-{f.name}"; n += 1
            tree.write(rel, f.read_bytes(), o); keep.add(rel)
    mark, glibc = PREFIX.encode(), (2, 17)
    for rel in sorted(keep):
        p = tree.root / rel
        if p.is_symlink():
            target = os.readlink(p)
            if target.startswith("/") or os.path.normpath(os.path.join(os.path.dirname(rel), target)).startswith(".."): sys.exit(f"{name}: {rel} leads out of the pack")
            files.append({"p": rel, "l": target}); continue
        data = p.read_bytes()
        e = {"p": rel, "s": len(data), "h": hashlib.sha256(data).hexdigest()}
        if p.stat().st_mode & 0o111: e["x"] = 1
        if mark in data: e["r"] = "octave" if rel.endswith("/octave_packages") else "bin" if b"\0" in data else "text"
        if data[:4] == b"\x7fELF" and not pack.get("own_libc"): glibc = max([glibc, *((2, int(m.group(1))) for v in wanted(p) if (m := re.match(r"GLIBC_2\.(\d+)", v)))])
        if e["h"] in own: e["same"] = own[e["h"]]
        elif e["h"] in have and len(data) > 4096: e["from"], e["same"] = have[e["h"]]
        else: blobs.append(rel); own[e["h"]] = rel; size += len(data)
        files.append(e)
    for e in files:
        if "h" in e and "same" not in e and not e.get("r"): shared.setdefault(e["h"], (name, e["p"]))
    versions = {o: tree.parts[o]["version"] for o in tree.parts}
    tools = {}
    for id, t in pack.get("tools", {}).items():
        if t["path"] not in keep: sys.exit(f"{name}: the program {t['path']} of {id} is not in the pack")
        v = sha(HERE / t["version_of"])[:12] if "version_of" in t else t.get("version") or versions[t["package"]]
        tools[id] = {"path": t["path"], "version": re.sub(r"^\d+:|[+-].*$", "", v) if "package" in t else v, **{k: t[k] for k in ("env", "check", "says") if k in t}}
    manifest = {"format": "crimson-pack/1", "name": name, "version": version, "title": pack["title"], "summary": pack["summary"], "arch": "linux-amd64", "glibc": "" if pack.get("own_libc") else "%d.%d" % glibc,
                "requires": pack.get("requires", []), "prefix": PREFIX, "size": size, "tools": tools, "modules": pack.get("modules", []),
                "components": [{k: v for k, v in tree.parts[o].items() if k != "licenses"} for o in owners], "files": files}
    text = json.dumps(manifest, separators=(",", ":"), sort_keys=True).encode()
    path, tmp = out / f"{name}-{version}.pack", out / f".{name}.tmp"
    for old in out.glob(f"{name}-*.pack"): old.unlink()
    level = os.environ.get("CRIMSON_PACKS_LEVEL", "19")
    z = subprocess.Popen([zstd(), f"-{level}", "--long=27", "-T4", "--jobsize=64M", "-qf", "-o", tmp], stdin=subprocess.PIPE)
    with tarfile.open(fileobj=z.stdin, mode="w|", format=tarfile.USTAR_FORMAT if len(max(blobs, key=len)) < 99 else tarfile.PAX_FORMAT) as t:
        def add(n, data):
            i = tarfile.TarInfo(n); i.size, i.mtime, i.mode = len(data), EPOCH, 0o644; t.addfile(i, io.BytesIO(data))
        add("manifest.json", text)
        for rel in blobs: add(rel, (tree.root / rel).read_bytes())
    z.stdin.close()
    if z.wait(): sys.exit("zstd failed")
    tmp.rename(path)
    info = {"file": path.name, "sha256": sha(path), "id": hashlib.sha256(text).hexdigest(), "version": version, "title": pack["title"], "summary": pack["summary"], "requires": pack.get("requires", []), "tools": sorted(tools), "packed": path.stat().st_size, "unpacked": size, "files": len(files), "components": len(owners)}
    say(f"{name}: {info['packed'] / 1e6:.0f} MB packed, {size / 1e6:.0f} MB unpacked ({sum(e['s'] for e in files if e.get('from')) / 1e6:.0f} MB shared with other packs), {len(files)} files of {len(owners)} packages")
    return info


def manifest_of(path):
    z = subprocess.Popen([zstd(), "-dqc", "--long=27", str(path)], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    with tarfile.open(fileobj=z.stdout, mode="r|") as t: m = json.load(t.extractfile(t.next()))
    z.kill(); z.wait()
    return m


def cmd_notices(args):
    """Lists every component of the built packs: licence, source, hashes."""
    packs, index = Path(args[0]), json.loads((HERE.parent / "internal/packs/known.json").read_text())
    def cell(x): return str(x).replace("|", "\\|").replace("\n", " ")
    out = ["# What is inside Crimson's solver packs", "",
           "Made by `packaging/packs.py notices` from the packs themselves; do not edit.", "",
           "Each component is listed with its licence, the address and SHA-256 of the file it was taken from, and where its exact source is. The licence texts are in every pack, in `share/licenses/COMPONENT/`. "
           "conda-forge builds (`conda.anaconda.org`) name the upstream source with its hash, and the recipe with its patches at the commit it was built from. Ubuntu builds (`archive.ubuntu.com`) name the complete source package. "
           "What Crimson itself changes in them is in `packaging/recipe.toml` (`[[patch]]`): files left out, paths, and the patches listed there.", ""]
    for name in sorted(index, key=lambda n: (n != "core", n)):
        m = manifest_of(packs / index[name]["file"])
        out += [f"## {name} {m['version']}", "", f"{m['title']}: {m['summary']} {len(m['components'])} components, {index[name]['packed'] / 1e6:.0f} MB, {m['size'] / 1e6:.0f} MB installed.", "", "| Component | Version | Licence | Taken from | Source |", "| --- | --- | --- | --- | --- |"]
        for c in m["components"]:
            src = "<br>".join(s["url"] + (f" sha256:{s['sha256']}" if "sha256" in s else f" sha512:{s['sha512']}" if "sha512" in s else f" at {s['rev']}" if "rev" in s else "") for s in c["source"]) or "no source of its own"
            if c.get("recipe"): src += f"<br>recipe {c['recipe']}"
            out.append(f"| {cell(c['name'])} | {cell(c['version'])} | {cell(c['license'])} | {cell(c['download'])} sha256:{c['sha256']} | {cell(src)} |")
        out.append("")
    Path(args[1]).write_text("\n".join(out))
    doc = HERE.parent / "docs/PACKS.md"
    text, rows = doc.read_text(), ""
    for name in sorted(index, key=lambda n: (n != "core", n)):
        m, k = manifest_of(packs / index[name]["file"]), index[name]
        rows += f"| `{name}` | {m['summary']}{' Needs ' + ', '.join(m['requires']) + '.' if m['requires'] else ''} | {k['packed'] / 1e6:.0f} MB | {k['unpacked'] / 1e6:.0f} MB | {m['glibc'] or 'its own'} |\n"
    total = [sum(k[w] for k in index.values()) / 1e9 for w in ("packed", "unpacked")]
    rows += f"| all | {sum(k['components'] for k in index.values())} components | {total[0]:.2f} GB | {total[1]:.2f} GB | |\n"
    doc.write_text(re.sub(r"(<!-- packs -->\n).*?(<!-- /packs -->)", lambda g: g.group(1) + "| Pack | Holds | File | Unpacked | glibc |\n| --- | --- | --- | --- | --- |\n" + rows + g.group(2), text, flags=re.S))


if __name__ == "__main__":
    cmds = {"lock": cmd_lock, "fetch": cmd_fetch, "build": cmd_build, "notices": cmd_notices}
    if len(sys.argv) < 2 or sys.argv[1] not in cmds or sys.argv[1] == "build" and len(sys.argv) < 3 or sys.argv[1] == "notices" and len(sys.argv) < 4: sys.exit(__doc__)
    cmds[sys.argv[1]](sys.argv[2:])
