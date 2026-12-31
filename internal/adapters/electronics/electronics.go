// Package electronics simulates circuits with ngspice and reads KiCad boards
// and schematics.
//
// The four circuit analyses are safe: the netlist ngspice sees is always
// written here from checked numbers and names, never copied from a file. An
// imported .cir file goes through a parser that understands a small part of
// SPICE and refuses the rest. Running a complete user deck is a separate
// operation with code risk, because a deck can run shell commands.
package electronics

import (
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/study"
	"github.com/apv022/crimson/internal/tools"
)

const domain = "electronics"

func init() {
	tools.Define(tools.Def{
		ID: "ngspice", Name: "ngspice", Domain: domain, Env: "NGSPICE_PATH",
		Binaries: []string{"ngspice"}, VersionArgs: []string{"-v"}, VersionRe: `ngspice-(\S+)`,
		License: "BSD-3-Clause and others", Homepage: "https://ngspice.sourceforge.io/",
		Install: map[string]string{"apt": "sudo apt install ngspice", "pacman": "sudo pacman -S ngspice"},
	})
	tools.Define(tools.Def{
		ID: "kicad-cli", Name: "KiCad 8 or newer (kicad-cli)", Domain: domain, Env: "KICAD_CLI_PATH",
		Binaries: []string{"kicad-cli"}, VersionArgs: []string{"version"}, VersionRe: `(?m)^(\d+\.\d+\S*)`,
		License: "GPL-3.0-or-later", Homepage: "https://www.kicad.org/",
		Install: map[string]string{
			"apt":    "Ubuntu 24.04 ships 7.0, which is too old; see https://www.kicad.org/download/ubuntu/",
			"pacman": "sudo pacman -S kicad",
		},
		Check: checkKiCad,
	})
	for _, f := range []op.Func{opOperatingPoint, opDCSweep, opTransient, opAC, opImport, opDeck, opBoard, opSchematic, opDRC, opERC} {
		op.Register(f)
	}
	study.RegisterMigrator(study.Migrator{Name: "circuit-json", Match: isJSON, Convert: convertCircuitJSON})
	study.RegisterMigrator(study.Migrator{Name: "circuit-netlist", Match: isNetlist, Convert: convertNetlist})
}
