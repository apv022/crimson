package cfd

import "math"

// Reference data for the lid-driven cavity.
//
// ghia: U. Ghia, K. N. Ghia and C. T. Shin, "High-Re solutions for
// incompressible flow using the Navier-Stokes equations and a multigrid
// method", J. Comput. Phys. 48 (1982) 387-411, Tables I, II and V (129 x 129
// grid). The numbers were read from the text layer of a scan of the paper
// (ftp.demec.ufpr.br/CFD/bibliografia/Ghia_Ghia_Shin_1982.pdf) and compared
// with an independent transcription (gist.github.com/ivan-pi, ids
// 3e9326d18a366ffe6a8e5bfda6353219 and caa6c6737d36a9140fbcf2ea59c78b3c).
// They agree except in two entries of Table II, where the paper's value is
// used: Re 1000 at x = 0.9063 (-0.51550, also quoted by Marchi et al.; the
// transcription has -0.51500) and Re 400 at x = 0.5 (0.05188; the
// transcription has 0.05186).
//
// marchi: C. H. Marchi, R. Suero and L. K. Araki, "The lid-driven square
// cavity flow: numerical solution with a 1024 x 1024 grid", J. Braz. Soc.
// Mech. Sci. Eng. 31 (2009) 186-198: extrapolated values with estimated
// numerical errors below 1e-4. Read from the publisher's PDF (SciELO).
type cavityReference struct {
	u, v []float64 // at ghiaY and ghiaX; NaN where the entry is not used
	psi  float64   // Ghia, Table V
	x, y float64

	marchi struct{ psi, u, v, vmax float64 }
}

var (
	ghiaY = []float64{0, 0.0547, 0.0625, 0.0703, 0.1016, 0.1719, 0.2813, 0.4531, 0.5000, 0.6172, 0.7344, 0.8516, 0.9531, 0.9609, 0.9688, 0.9766, 1}
	ghiaX = []float64{0, 0.0625, 0.0703, 0.0781, 0.0938, 0.1563, 0.2266, 0.2344, 0.5000, 0.8047, 0.8594, 0.9063, 0.9453, 0.9531, 0.9609, 0.9688, 1}
)

// misprint is Re 400 at x = 0.9063 in Table II, printed as -0.23827. Its
// neighbours are -0.44993 and -0.22847, so it cannot lie on the curve;
// readers have reported it as an error in the paper. It is left out.
const misprint = -0.23827

var references = map[float64]cavityReference{
	100: {
		u:   []float64{0, -0.03717, -0.04192, -0.04775, -0.06434, -0.10150, -0.15662, -0.21090, -0.20581, -0.13641, 0.00332, 0.23151, 0.68717, 0.73722, 0.78871, 0.84123, 1},
		v:   []float64{0, 0.09233, 0.10091, 0.10890, 0.12317, 0.16077, 0.17507, 0.17527, 0.05454, -0.24533, -0.22445, -0.16914, -0.10313, -0.08864, -0.07391, -0.05906, 0},
		psi: -0.103423, x: 0.6172, y: 0.7344,
		marchi: struct{ psi, u, v, vmax float64 }{-0.1035212, -0.2140417, -0.253804, 0.179572814},
	},
	400: {
		u:   []float64{0, -0.08186, -0.09266, -0.10338, -0.14612, -0.24299, -0.32726, -0.17119, -0.11477, 0.02135, 0.16256, 0.29093, 0.55892, 0.61756, 0.68439, 0.75837, 1},
		v:   []float64{0, 0.18360, 0.19713, 0.20920, 0.22965, 0.28124, 0.30203, 0.30174, 0.05188, -0.38598, -0.44993, math.NaN(), -0.22847, -0.19254, -0.15663, -0.12146, 0},
		psi: -0.113909, x: 0.5547, y: 0.6055,
		marchi: struct{ psi, u, v, vmax float64 }{-0.11398887, -0.3287295, -0.454058, 0.30383231},
	},
	1000: {
		u:   []float64{0, -0.18109, -0.20196, -0.22220, -0.29730, -0.38289, -0.27805, -0.10648, -0.06080, 0.05702, 0.18719, 0.33304, 0.46604, 0.51117, 0.57492, 0.65928, 1},
		v:   []float64{0, 0.27485, 0.29012, 0.30353, 0.32627, 0.37095, 0.33075, 0.32235, 0.02526, -0.31966, -0.42665, -0.51550, -0.39188, -0.33714, -0.27669, -0.21388, 0},
		psi: -0.117929, x: 0.5313, y: 0.5625,
		marchi: struct{ psi, u, v, vmax float64 }{-0.118936708, -0.3885721, -0.527056, 0.3769471},
	},
}

func referenceFor(re float64) (cavityReference, bool) {
	for k, r := range references {
		if math.Abs(re-k) <= 1e-9*k {
			return r, true
		}
	}
	return cavityReference{}, false
}

// deviation compares a computed curve with reference points, ignoring the
// walls, where both are given.
func deviation(xs, ys, refX, refY []float64) (rms, worst float64, at []float64) {
	n := 0
	at = make([]float64, len(refX))
	for i, x := range refX {
		at[i] = lagrange(xs, ys, x)
		if i == 0 || i == len(refX)-1 || math.IsNaN(refY[i]) {
			continue
		}
		d := math.Abs(at[i] - refY[i])
		rms += d * d
		worst = math.Max(worst, d)
		n++
	}
	return math.Sqrt(rms / float64(n)), worst, at
}
