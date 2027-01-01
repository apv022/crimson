package electronics

import (
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/apv022/crimson/internal/jobs"
	"github.com/apv022/crimson/internal/tools"
)

const demos = "/usr/share/kicad/demos"

// reference numbers from KiCad's own library for each demo board.
const pcbnewScript = `
import json, sys, pcbnew
out = {}
for path in sys.argv[1:]:
    b = pcbnew.LoadBoard(path)
    poly = pcbnew.SHAPE_POLY_SET()
    closed = b.GetBoardPolygonOutlines(poly)
    tracks = [t for t in b.GetTracks() if t.Type() != pcbnew.PCB_VIA_T]
    vias = [t for t in b.GetTracks() if t.Type() == pcbnew.PCB_VIA_T]
    out[path] = dict(footprints=len(b.GetFootprints()), pads=sum(len(f.Pads()) for f in b.GetFootprints()),
        nets=len([n for n in b.GetNetsByName().keys() if str(n)]), copper=b.GetCopperLayerCount(), tracks=len(tracks), vias=len(vias),
        length=sum(t.GetLength() for t in tracks) / 1e6, closed=bool(closed), area=poly.Area() / 1e12 if closed else 0,
        padpos=sorted([round(p.GetPosition().x / 1e6, 3), round(p.GetPosition().y / 1e6, 3)] for f in b.GetFootprints() for p in f.Pads()))
print("RESULT" + json.dumps(out))
`

func TestBoardsAgainstKiCad(t *testing.T) {
	boards, _ := filepath.Glob(demos + "/*/*.kicad_pcb")
	if len(boards) == 0 {
		t.Skip("the kicad-demos package is not installed")
	}
	out, err := exec.Command("/usr/bin/python3", append([]string{"-c", pcbnewScript}, boards...)...).Output()
	_, text, ok := strings.Cut(string(out), "RESULT")
	if err != nil || !ok {
		t.Skipf("KiCad's Python module is not available: %v", err)
	}
	var want map[string]struct {
		Footprints, Pads, Nets, Copper, Tracks, Vias int
		Length, Area                                 float64
		Closed                                       bool
		Padpos                                       [][2]float64
	}
	if err := json.Unmarshal([]byte(text), &want); err != nil {
		t.Fatal(err)
	}
	for _, path := range boards {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		b, err := parseBoard(data)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		w := want[path]
		name := filepath.Base(path)
		length := 0.0
		pads := [][2]float64{}
		for _, x := range b.Tracks {
			length += x.Length
		}
		for _, f := range b.Footprints {
			for _, p := range f.Pads {
				pads = append(pads, [2]float64{p.At.x, p.At.y})
			}
		}
		if len(b.Footprints) != w.Footprints || len(pads) != w.Pads || len(b.Nets) != w.Nets || len(b.copper()) != w.Copper || len(b.Tracks) != w.Tracks || len(b.Vias) != w.Vias {
			t.Errorf("%s: footprints %d/%d pads %d/%d nets %d/%d copper %d/%d tracks %d/%d vias %d/%d", name, len(b.Footprints), w.Footprints, len(pads), w.Pads, len(b.Nets), w.Nets, len(b.copper()), w.Copper, len(b.Tracks), w.Tracks, len(b.Vias), w.Vias)
		}
		if math.Abs(length-w.Length) > 1e-4*w.Length {
			t.Errorf("%s: track length %g, KiCad %g", name, length, w.Length)
		}
		closed := len(b.Loops) > 0 && len(b.Open) == 0
		if closed != w.Closed && w.Closed {
			t.Errorf("%s: outline closed %v, KiCad %v", name, closed, w.Closed)
		}
		if closed && w.Closed && math.Abs(b.Area-w.Area*1) > 1e-3*w.Area {
			t.Errorf("%s: area %g, KiCad %g", name, b.Area, w.Area)
		}
		// Every pad is within 2 um of where KiCad puts it.
		sort.Slice(pads, func(i, j int) bool { return pads[i][0] < pads[j][0] })
		for _, q := range w.Padpos {
			i := sort.Search(len(pads), func(i int) bool { return pads[i][0] >= q[0]-0.002 })
			found := false
			for ; i < len(pads) && pads[i][0] <= q[0]+0.002; i++ {
				found = found || math.Abs(pads[i][1]-q[1]) <= 0.002
			}
			if !found {
				t.Errorf("%s: no pad at %v", name, q)
				break
			}
		}
	}
	t.Logf("%d boards agree with KiCad", len(boards))
}

// netSets reads KiCad's own netlist export: the pins of each net.
func netSets(t *testing.T, cli, sch string) []string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "n.net")
	if msg, err := exec.Command(cli, "sch", "export", "netlist", "--format", "kicadsexpr", "-o", out, sch).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, msg)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	root, err := parseSexpr(data)
	if err != nil {
		t.Fatal(err)
	}
	var sets []string
	for _, n := range root.get("nets").all("net") {
		var pins []string
		for _, k := range n.all("node") {
			pins = append(pins, k.get("ref").str(1)+"."+k.get("pin").str(1))
		}
		sort.Strings(pins)
		sets = append(sets, strings.Join(pins, " "))
	}
	sort.Strings(sets)
	return sets
}

func TestSchematicsAgainstKiCad(t *testing.T) {
	cli, err := exec.LookPath("kicad-cli")
	if err != nil {
		t.Skip("kicad-cli is not installed")
	}
	// Every single-sheet demo without buses.
	tested := 0
	for _, name := range []string{"custom_pads_test/custom_pads_test", "ecc83/ecc83-pp", "ecc83/ecc83-pp_v2", "electric/electric", "sonde xilinx/sonde xilinx", "stickhub/StickHub", "test_pads_inside_pads/test_pads_inside_pads", "test_xil_95108/carte_test"} {
		path := filepath.Join(demos, name+".kicad_sch")
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		s, err := parseSchematic(data)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var got []string
		for _, n := range s.Nets {
			got = append(got, strings.Join(n.Pins, " "))
		}
		sort.Strings(got)
		want := netSets(t, cli, path)
		extra, missing := diff(got, want), diff(want, got)
		if len(extra)+len(missing) > 0 {
			t.Errorf("%s: %d nets, KiCad has %d\n only here: %.600q\n only KiCad: %.600q", name, len(got), len(want), extra, missing)
		}
		tested += len(want)
	}
	if tested == 0 {
		t.Skip("the kicad-demos package is not installed")
	}
	t.Logf("%d nets agree with KiCad", tested)
}

func diff(a, b []string) []string {
	have := map[string]int{}
	for _, s := range b {
		have[s]++
	}
	var out []string
	for _, s := range a {
		if have[s]--; have[s] < 0 {
			out = append(out, s)
		}
	}
	return out
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBoardOperation(t *testing.T) {
	b := newBench(t)
	b.file("pcb/divider.kicad_pcb", fixture(t, "divider.kicad_pcb"))
	r := b.ok("kicad.board", `{"board":"pcb/divider.kicad_pcb"}`)
	near(t, r, "footprints", 2, 0)
	near(t, r, "pads", 4, 0)
	near(t, r, "nets", 3, 0)
	near(t, r, "copper_layers", 2, 0)
	near(t, r, "vias", 1, 0)
	near(t, r, "board_width", 30, 1e-9)
	near(t, r, "board_height", 20, 1e-9)
	// 30 x 20 with four 2 mm corner radii and one 3 mm hole.
	near(t, r, "board_area", 600-(4-math.Pi)*4-math.Pi*2.25, 1e-4)
	near(t, r, "track_length", 10+5+math.Pi*2/2, 1e-6)
	near(t, r, "min_track_width", 0.25, 1e-9)
	near(t, r, "min_drill", 0.3, 1e-9)
	near(t, r, "outline_closed", 1, 0)
	svg, err := os.ReadFile(filepath.Join(b.p.Root, "runs", r.ID, "work", "board.svg"))
	if err != nil || !strings.Contains(string(svg), "<path") || strings.Contains(string(svg), "script") {
		t.Fatalf("%v %.200s", err, svg)
	}

	open := strings.Replace(fixture(t, "divider.kicad_pcb"), "(end 28 0)", "(end 27 0)", 1)
	b.file("pcb/open.kicad_pcb", open)
	r = b.ok("kicad.board", `{"board":"pcb/open.kicad_pcb"}`)
	near(t, r, "outline_closed", 0, 0)
	if !strings.Contains(strings.Join(r.Warnings, " "), "does not close near") {
		t.Errorf("%v", r.Warnings)
	}
	b.file("pcb/cut.kicad_pcb", open[:strings.Index(open, "(net 2 \"MID\")")])
	b.fails("kicad.board", `{"board":"pcb/cut.kicad_pcb"}`, "file ends inside a list")
	b.file("pcb/other.kicad_pcb", "(kicad_sch (version 1))")
	b.fails("kicad.board", `{"board":"pcb/other.kicad_pcb"}`, "not kicad_pcb")
}

func TestSchematicOperation(t *testing.T) {
	b := newBench(t)
	b.file("pcb/divider.kicad_sch", fixture(t, "divider.kicad_sch"))
	r := b.ok("kicad.schematic", `{"schematic":"pcb/divider.kicad_sch"}`)
	near(t, r, "components", 2, 0)
	near(t, r, "nets", 1, 0)
	near(t, r, "unconnected_pins", 0, 0)
	near(t, r, "without_footprint", 1, 0)
	v, err := jobs.LoadView(b.p, r.ID, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(v.Table.Rows)
	if string(got) != `[["GND",1,"R2.2"],["MID",2,"R1.2 R2.1"],["VIN",1,"R1.1"]]` {
		t.Errorf("%s", got)
	}
	if cli, err := exec.LookPath("kicad-cli"); err == nil {
		want := netSets(t, cli, filepath.Join("testdata", "divider.kicad_sch"))
		if strings.Join(want, "|") != "R1.1|R1.2 R2.1|R2.2" {
			t.Errorf("KiCad reads the fixture as %q", want)
		}
	}
}

func TestSexprBounds(t *testing.T) {
	for in, want := range map[string]string{
		strings.Repeat("(a ", 5000): "nested too deeply",
		`(a "b`:                     "never ends",
		`(a))`:                      "unmatched",
		`a`:                         "outside",
		``:                          "empty",
		"(a) (b)":                   "outside",
	} {
		if _, err := parseSexpr([]byte(in)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.20q: %v", in, err)
		}
	}
	n, err := parseSexpr([]byte("(a \"q\\\"\\n(\"\n b (c 1.5))"))
	if err != nil || n.str(1) != "q\"\n(" || n.get("c").num(1) != 1.5 || n.kids[2].line != 2 {
		t.Fatalf("%+v %v", n, err)
	}
}

func FuzzKiCad(f *testing.F) {
	for _, n := range []string{"divider.kicad_pcb", "divider.kicad_sch"} {
		b, err := os.ReadFile(filepath.Join("testdata", n))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if b, err := parseBoard(data); err == nil {
			b.svg(b.copper())
		}
		_, _ = parseSchematic(data)
	})
}

// The samples are written by hand after KiCad's source (rc_json_schema.h);
// they are not output of a real kicad-cli.
func TestRuleReports(t *testing.T) {
	r, err := readReport([]byte(fixture(t, "drc-format.json")), "drc", "x.kicad_pcb")
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]float64{"violations": 1, "unconnected": 1, "parity_issues": 0, "errors": 2, "warnings": 0, "excluded": 1} {
		if float64(r.Metrics[k].Value) != want {
			t.Errorf("%s = %v, want %v", k, r.Metrics[k].Value, want)
		}
	}
	r, err = readReport([]byte(fixture(t, "erc-format.json")), "erc", "x.kicad_sch")
	if err != nil || r.Metrics["violations"].Value != 2 || r.Metrics["warnings"].Value != 1 || len(r.Diagnostics) != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := readReport([]byte(`{"$schema":"https://schemas.kicad.org/drc.v2.json"}`), "drc", "x"); err == nil {
		t.Error("unknown format accepted")
	}
}

func TestKiCadVersionGate(t *testing.T) {
	for v, ok := range map[string]bool{"7.0.11": false, "8.0.0": true, "9.0.2": true, "10.0.1": true, "": false} {
		if err := checkKiCad(&tools.Tool{Version: v}); (err == nil) != ok {
			t.Errorf("%q: %v", v, err)
		}
	}
}

// TestRuleCheckRuns runs only where a KiCad 8 or newer exists; where an older
// one is installed it checks that the operation refuses it by name.
func TestRuleCheckRuns(t *testing.T) {
	b := newBench(t)
	b.file("divider.kicad_pcb", fixture(t, "divider.kicad_pcb"))
	b.file("divider.kicad_sch", fixture(t, "divider.kicad_sch"))
	_, err := tools.NewRegistry().Find("kicad-cli")
	if err != nil {
		if _, old := exec.LookPath("kicad-cli"); old == nil && !strings.Contains(err.Error(), "version 8 or newer") {
			t.Errorf("%v", err)
		}
		t.Skipf("not run against a real KiCad: %v", err)
	}
	b.ok("kicad.drc", `{"board":"divider.kicad_pcb"}`)
	b.ok("kicad.erc", `{"schematic":"divider.kicad_sch"}`)
}
