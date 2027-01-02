#!/bin/sh
# Removes Crimson and its solvers for this user. Projects and settings stay.
#   ./uninstall.sh [--keep-packs]
set -eu
keep=no
case ${1:-} in '') ;; --keep-packs) keep=yes ;; *) sed -n '2,3s/^# *//p' "$0"; exit 2 ;; esac
data=${XDG_DATA_HOME:-$HOME/.local/share}
app=$data/crimson/app
packs=${CRIMSON_PACKS:-$data/crimson/packs}
bin=$HOME/.local/bin/crimson
if [ -x "$app/crimson" ]; then "$app/crimson" stop >/dev/null 2>&1 || true; fi
if [ -L "$bin" ] && [ "$(readlink "$bin")" = "$app/crimson" ]; then rm "$bin"; fi
rm -f "$data/applications/crimson.desktop" "$data/icons/hicolor/scalable/apps/crimson.svg"
if [ $keep = no ]; then
	# Only what Crimson unpacked: folders with a pack.json, and its own hidden files.
	for d in "$packs"/*/ "$packs"/.new-*/ "$packs"/.old-*/; do
		if [ -e "${d}pack.json" ]; then rm -rf "$d"; else case $d in */.new-*|*/.old-*) rm -rf "$d" ;; esac; fi
	done
	rm -f "$packs/active.json" "$packs/.lock"
	rmdir "$packs" 2>/dev/null || true
fi
rm -rf "$app"
rmdir "$data/crimson" 2>/dev/null || true
echo "Crimson is removed. Your projects are untouched: they are in $HOME/Crimson or where you made them."
echo "Settings and the activity log are in ${CRIMSON_HOME:-${XDG_STATE_HOME:-$HOME/.local/state}/crimson}; delete that folder to forget them."
if command -v sol >/dev/null 2>&1; then echo "To remove the Sol app as well: sol app remove crimson"; fi
