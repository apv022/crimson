package electronics

import "testing"

// Files from anyone are read inside Crimson itself, so a reader must neither
// crash nor hang. Run with go test -fuzz=FuzzFiles to search further.
func FuzzFiles(f *testing.F) {
	for _, s := range []string{
		"title\nV1 in 0 PULSE(0 5 1n 1n)\nR1 in out 1k\nC1 out 0 1u ic=1\n.model d d(is=1e-14)\n.tran 1u 1m\n.end\n",
		"(kicad_pcb (version 20240108) (net 1 \"A\") (gr_line (start 0 0) (end 1 1) (layer \"Edge.Cuts\")) (gr_arc (start 0 0) (mid 1 1) (end 2 0) (layer \"Edge.Cuts\")) (gr_circle (center 0 0) (end 1 1) (layer \"Edge.Cuts\")) (footprint \"x\" (layer \"F.Cu\") (at 1 2 90) (pad \"1\" thru_hole circle (at 0 0) (size 1 1) (drill 0.5) (layers \"*.Cu\") (net 1 \"A\"))) (segment (start 0 0) (end 1 1) (width 0.2) (layer \"F.Cu\") (net 1)))",
		"(kicad_sch (version 20231120) (lib_symbols (symbol \"R\" (symbol \"R_1_1\" (pin passive line (at 0 1 0) (length 1) (name \"A\") (number \"1\"))))) (wire (pts (xy 0 0) (xy 1 0))) (label \"N\" (at 1 0 0)) (symbol (lib_id \"R\") (at 0 1 0) (unit 1) (property \"Reference\" \"R1\")))",
		"Title: x\nPlotname: Transient\nFlags: real\nNo. Variables: 2\nNo. Points: 1\nVariables:\n\t0\ttime\ttime\n\t1\tv(a)\tvoltage\nValues:\n 0\t0.0\n\t1.0\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(_ *testing.T, data []byte) {
		if c, models, err := parseNetlist(string(data)); err == nil {
			c.Temperature = 27
			_ = c.finish(models)
		}
		if b, err := parseBoard(data); err == nil {
			_ = b.svg(b.copper())
		}
		_, _ = parseSchematic(data)
		_, _ = parseRaw(data)
		_, _ = readReport(data, "drc", "x")
	})
}
