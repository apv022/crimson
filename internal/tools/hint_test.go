package tools

import "testing"

func TestInstallCommands(t *testing.T) {
	got := commands(map[string]string{"apt": "gcc-avr avr-libc", "pacman": "simavr (from the AUR)", "other": "conda-forge: ngspice"})
	want := map[string]string{"apt": "sudo apt install gcc-avr avr-libc", "pacman": "simavr (from the AUR)", "other": "conda-forge: ngspice"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q", k, got[k])
		}
	}
	if got := commands(map[string]string{"apt": "see https://www.kicad.org/"}); got["apt"] != "see https://www.kicad.org/" {
		t.Error("advice was prefixed as if it were package names")
	}
}
