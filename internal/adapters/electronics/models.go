package electronics

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Model is one device model card with numeric parameters only.
type Model struct {
	Name   string             `json:"name"`
	Type   string             `json:"type"` // D, NPN, PNP, NMOS, PMOS
	Params map[string]float64 `json:"params"`
	Note   string             `json:"-"`
}

// builtin holds the models a component can name. The generic ones are round
// textbook numbers. The part numbers use parameter sets that circulate in
// public SPICE libraries; they are typical values, not a datasheet guarantee.
var builtin = []Model{
	{"diode", "D", map[string]float64{"is": 1e-14, "n": 1}, "generic silicon diode, ideal exponential, no capacitance"},
	{"1n4148", "D", map[string]float64{"is": 2.52e-9, "rs": 0.568, "n": 1.752, "cjo": 4e-12, "m": 0.4, "tt": 20e-9, "bv": 110, "ibv": 1e-4}, "small-signal switching diode, typical"},
	{"npn", "NPN", map[string]float64{"is": 1e-16, "bf": 100, "vaf": 100}, "generic NPN, beta 100, Early voltage 100 V"},
	{"pnp", "PNP", map[string]float64{"is": 1e-16, "bf": 100, "vaf": 100}, "generic PNP, beta 100, Early voltage 100 V"},
	{"2n3904", "NPN", map[string]float64{"is": 6.734e-15, "xti": 3, "eg": 1.11, "vaf": 74.03, "bf": 416.4, "ne": 1.259, "ise": 6.734e-15, "ikf": 0.06678, "xtb": 1.5, "br": 0.7371, "nc": 2, "rc": 1, "cjc": 3.638e-12, "mjc": 0.3085, "vjc": 0.75, "fc": 0.5, "cje": 4.493e-12, "mje": 0.2593, "vje": 0.75, "tr": 239.5e-9, "tf": 301.2e-12, "itf": 0.4, "vtf": 4, "xtf": 2, "rb": 10}, "small-signal NPN, typical"},
	{"2n3906", "PNP", map[string]float64{"is": 1.41e-15, "xti": 3, "eg": 1.11, "vaf": 18.7, "bf": 180.7, "ne": 1.5, "ikf": 0.08, "xtb": 1.5, "br": 4.977, "nc": 2, "rc": 2.5, "cjc": 9.728e-12, "mjc": 0.5776, "vjc": 0.75, "fc": 0.5, "cje": 8.063e-12, "mje": 0.3677, "vje": 0.75, "tr": 33.42e-9, "tf": 179.3e-12, "itf": 0.4, "vtf": 4, "xtf": 6, "rb": 10}, "small-signal PNP, typical"},
	{"nmos", "NMOS", map[string]float64{"vto": 1, "kp": 1e-4, "lambda": 0.01}, "generic square-law (level 1) NMOS, Vth 1 V, KP 100 uA/V^2"},
	{"pmos", "PMOS", map[string]float64{"vto": -1, "kp": 4e-5, "lambda": 0.01}, "generic square-law (level 1) PMOS, Vth -1 V, KP 40 uA/V^2"},
}

// modelParams lists the accepted parameters per device: the standard diode,
// Gummel-Poon and level 1 MOS sets. Anything else is refused so that a typo
// is an error, and so that no model card can select another device family.
var modelParams = map[string]string{
	"D":   "is js jsw rs n tt cjo cj0 cj vj pb m mj eg xti kf af fc bv ibv nbv ikf ik ikr tnom isr nr",
	"NPN": "is bf nf vaf va ikf ik ise ne br nr var vb ikr isc nc rb irb rbm re rc cje vje pe mje me tf xtf vtf itf ptf cjc vjc pc mjc mc xcjc tr cjs vjs ps mjs ms xtb eg xti kf af fc tnom",
	"NMOS": "level vto kp gamma phi lambda rd rs cbd cbs is pb cgso cgdo cgbo rsh cj mj cjsw mjsw js tox nsub nss tpg ld uo " +
		"kf af fc tnom",
}

func init() {
	modelParams["PNP"] = modelParams["NPN"]
	modelParams["PMOS"] = modelParams["NMOS"]
}

var modelNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,39}$`)

func (m *Model) check() error {
	m.Name = strings.ToLower(strings.TrimSpace(m.Name))
	m.Type = strings.ToUpper(strings.TrimSpace(m.Type))
	if !modelNameRe.MatchString(m.Name) {
		return fmt.Errorf("model name %q: use letters, digits, _ . -", m.Name)
	}
	known, ok := modelParams[m.Type]
	if !ok {
		return fmt.Errorf("model %s: type %q is not supported (D, NPN, PNP, NMOS, PMOS)", m.Name, m.Type)
	}
	allowed := strings.Fields(known)
	out := map[string]float64{}
	for k, v := range m.Params {
		k = strings.ToLower(k)
		if !slices.Contains(allowed, k) {
			return fmt.Errorf("model %s: parameter %q is not supported for %s", m.Name, k, m.Type)
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("model %s: %s must be a finite number", m.Name, k)
		}
		if k == "level" && v != 1 {
			return fmt.Errorf("model %s: only level 1 MOSFET models are supported, not level %g", m.Name, v)
		}
		out[k] = v
	}
	m.Params = out
	return nil
}

func (m Model) card() string {
	keys := make([]string, 0, len(m.Params))
	for k := range m.Params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	fmt.Fprintf(&b, ".model %s %s(", m.Name, strings.ToLower(m.Type))
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(k + "=" + num(m.Params[k]))
	}
	b.WriteString(")")
	return b.String()
}

func builtinNames() string {
	names := make([]string, len(builtin))
	for i, m := range builtin {
		names[i] = m.Name
	}
	return strings.Join(names, ", ")
}
