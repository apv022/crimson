#!/bin/sh
# Installs Crimson for this user: no root, no network.
#   ./install.sh [--only core,cad] [--no-sol] [--no-desktop-entry]
# Run it again, or the one of a newer version, to upgrade. Projects stay as they are.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
only= sol=yes entry=yes
while [ $# -gt 0 ]; do
	case $1 in
	--only) [ $# -gt 1 ] || { echo "--only needs pack names, such as core,cad" >&2; exit 2; }; only=$2; shift ;;
	--only=*) only=${1#--only=} ;;
	--no-sol) sol=no ;;
	--no-desktop-entry) entry=no ;;
	-h|--help) sed -n '2,4s/^# *//p' "$0"; exit 0 ;;
	*) echo "install.sh does not know $1 (see --help)" >&2; exit 2 ;;
	esac
	shift
done
fail() { echo "Crimson was not installed: $*" >&2; exit 1; }

[ "$(uname -s)" = Linux ] || fail "this package is for Linux."
case $(uname -m) in x86_64|amd64) ;; *) fail "this package is for x86-64 computers and this one is $(uname -m)." ;; esac
[ -n "${HOME:-}" ] && [ -d "$HOME" ] || fail "HOME does not name a folder."
cd "$here"
echo "Checking the files"
if command -v sha256sum >/dev/null 2>&1; then
	sha256sum --quiet -c SHA256SUMS || fail "a file is damaged or incomplete. Copy or download the package again."
else
	echo "sha256sum is not here; the packs are still checked while they are unpacked."
fi

data=${XDG_DATA_HOME:-$HOME/.local/share}
app=$data/crimson/app
bin=$HOME/.local/bin
chosen=${only:+--only=$only}
# Architecture, processor, C library, free space and folder, before anything changes.
./crimson setup --check --packs packs $chosen || fail "see above."

if [ -x "$app/crimson" ]; then "$app/crimson" stop >/dev/null 2>&1 || true; fi
echo "Installing the program"
mkdir -p "$data/crimson" "$bin"
rm -rf "$app.new"; mkdir "$app.new"
cp crimson crimson-desktop icon.svg LICENSE THIRD-PARTY-NOTICES.md PROVENANCE.md README.txt uninstall.sh "$app.new/"
chmod 755 "$app.new/crimson" "$app.new/crimson-desktop" "$app.new/uninstall.sh"
rm -rf "$app.old"
if [ -d "$app" ]; then mv "$app" "$app.old"; fi
mv "$app.new" "$app"
rm -rf "$app.old"

if [ -e "$bin/crimson" ] && [ ! -L "$bin/crimson" ]; then
	echo "$bin/crimson is another file and was left alone; Crimson is $app/crimson" >&2
else
	ln -sf "$app/crimson" "$bin/crimson"
fi

echo "Unpacking the solvers; this takes a minute or two"
"$app/crimson" setup --packs "$here/packs" $chosen || { echo "The program is installed but not every solver. Fix the cause and run install.sh again." >&2; exit 1; }

if [ $entry = yes ]; then
	mkdir -p "$data/applications" "$data/icons/hicolor/scalable/apps"
	cp icon.svg "$data/icons/hicolor/scalable/apps/crimson.svg"
	cat >"$data/applications/crimson.desktop" <<END
[Desktop Entry]
Type=Application
Name=Crimson
Comment=Engineering workbench
Exec="$app/crimson" app
Icon=crimson
Categories=Education;Science;Engineering;
Terminal=false
END
fi

if [ $sol = yes ] && command -v sol >/dev/null 2>&1; then
	if sol app list >/dev/null 2>&1; then
		tmp=$(mktemp -d)
		"$app/crimson" sol-install "$tmp/crimson" >/dev/null
		if sol app install "$tmp/crimson"; then echo "Installed as a Sol app too; it uses the same solvers."; else echo "Sol did not take the app. Try: crimson sol-install DIR && sol app install DIR" >&2; fi
		rm -rf "$tmp"
	else
		echo "Sol is here but does not answer. Start it and run install.sh again to add the Sol app."
	fi
fi

echo
"$app/crimson" version
case ":${PATH:-}:" in
*":$bin:"*) echo "Start it with: crimson app" ;;
*) echo "Start it with: $bin/crimson app   (add $bin to PATH to type just crimson)" ;;
esac
