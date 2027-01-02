#!/bin/sh
# Installs a built distribution in a bare Ubuntu without Python, compilers,
# solvers, Git or network, and runs example projects there. Needs root,
# debootstrap and bubblewrap.
#   scripts/packs_offline.sh DIST-FOLDER WORK-FOLDER [example ...]
set -eu
[ $# -ge 2 ] || { sed -n '2,5s/^# *//p' "$0"; exit 2; }
dist=$(cd "$1" && pwd); mkdir -p "$2"; work=$(cd "$2" && pwd); shift 2
repo=$(cd "$(dirname "$0")/.." && pwd)
suite=${SUITE:-noble} root=$work/root-${SUITE:-noble}
[ -e "$root/etc/os-release" ] || debootstrap --variant=minbase "$suite" "$root" "${MIRROR:-http://archive.ubuntu.com/ubuntu}"
mkdir -p "$root/data" "$root/dist" "$root/repo" "$work/data/home" "$work/data/tmp"
box() {
	bwrap --bind "$root" / --proc /proc --dev /dev --tmpfs /tmp --tmpfs /run --bind "$work/data" /data --ro-bind "$dist" /dist --ro-bind "$repo" /repo \
		--unshare-net --unshare-pid --die-with-parent --cap-add ALL --clearenv --setenv HOME /data/home --setenv TMPDIR /data/tmp \
		--setenv PATH /data/home/.local/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin --setenv LANG C.UTF-8 --chdir /data -- "$@"
}
for p in python3 gcc git octave ngspice bwrap; do
	if box sh -c "command -v $p" >/dev/null; then echo "$p is in $root, so this would prove nothing" >&2; exit 1; fi
done
box /dist/install.sh
box crimson doctor | sed -n '1,2p;/^ok/p'
box sh -c 'exec "$HOME"/.local/share/crimson/packs/core-*/bin/python3 /repo/scripts/run_examples.py "$HOME/.local/bin/crimson" "$@"' sh "$@"
