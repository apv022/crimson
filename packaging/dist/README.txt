Crimson @VERSION@ for Linux on x86-64

A local engineering workbench with its solvers inside. Nothing is downloaded
when you install or use it.

Install       ./install.sh
Start         crimson app          (its own window, or your browser)
              crimson serve        (a server without a window)
As a Sol app  install.sh adds it when Sol is running. Or only that:
              sol app install .    (this folder; the solvers are unpacked on the first start)
Some solvers  ./install.sh --only core,cad
Upgrade       run the install.sh of the newer version; projects are kept
Remove        ~/.local/share/crimson/app/uninstall.sh

Needs: a 64-bit Intel or AMD processor with SSE4.2 (any since about 2009),
glibc 2.28 or newer (Debian 10, Ubuntu 20.04, Fedora 29 and later; the window
pack needs 2.34, Ubuntu 22.04), a kernel with user namespaces for the sandbox,
and @DISK@ of free disk space for everything.

Packs
@PACKS@
Licences: LICENSE is Crimson's own (AGPL-3.0). PROVENANCE.md lists every
component of the packs with its licence, its hash and where its source is.
Every pack also holds the licence texts, in share/licenses.
Check the files yourself with: sha256sum -c SHA256SUMS
