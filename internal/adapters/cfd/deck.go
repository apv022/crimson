package cfd

import (
	"context"
	"fmt"
	"math"
	"path"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/tools"
)

// deck writes a two-dimensional OpenFOAM case from numbers only. Every value
// placed in a file is formatted here from a float or an int, or is one of the
// constant strings below, so a parameter can never add a dictionary entry.
type deck struct {
	width, height float64 // m
	nx, ny        int
	nu            float64 // m^2/s
	scheme        string  // key of schemes
	tolerance     float64 // steady residual control
	iterations    int
	transient     bool
	patches       string // boundary block of blockMeshDict
	u, p          string // boundaryField contents
	start         float64
}

func (d deck) depth() float64 { return min(d.width/float64(d.nx), d.height/float64(d.ny)) }

func num(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

func foamFile(class, object, body string) []byte {
	return []byte("// Written by Crimson from typed parameters.\nFoamFile\n{\n    version 2.0;\n    format ascii;\n    class " + class + ";\n    object " + object + ";\n}\n\n" + body)
}

// schemes maps the choice to the convection scheme of the momentum equation.
var schemes = map[string]string{
	"linear":       "Gauss linear",
	"linearUpwind": "Gauss linearUpwind grad(U)",
	"upwind":       "Gauss upwind",
}

const schemeDoc = "linear is central differencing (second order); linearUpwind is second order and more robust; upwind is first order and smears the flow, useful to see numerical diffusion"

func (d deck) write(env *op.Env, dir string) error {
	w, h, z := num(d.width), num(d.height), num(d.depth())
	mesh := fmt.Sprintf(`convertToMeters 1;

vertices
(
    (0 0 0) (%[1]s 0 0) (%[1]s %[2]s 0) (0 %[2]s 0)
    (0 0 %[3]s) (%[1]s 0 %[3]s) (%[1]s %[2]s %[3]s) (0 %[2]s %[3]s)
);

blocks ( hex (0 1 2 3 4 5 6 7) (%[4]d %[5]d 1) simpleGrading (1 1 1) );

edges ( );

boundary
(
%[6]s    frontAndBack { type empty; faces ( (0 3 2 1) (4 5 6 7) ); }
);

mergePatchPairs ( );
`, w, h, z, d.nx, d.ny, d.patches)

	conv, ok := schemes[d.scheme]
	if !ok {
		return fmt.Errorf("unknown scheme %q", d.scheme)
	}
	ddt := "steadyState"
	if d.transient {
		ddt = "Euler"
	} else {
		conv = "bounded " + conv
	}
	fvSchemes := `ddtSchemes { default ` + ddt + `; }
gradSchemes { default Gauss linear; }
divSchemes
{
    default none;
    div(phi,U) ` + conv + `;
    div((nuEff*dev2(T(grad(U))))) Gauss linear;
}
laplacianSchemes { default Gauss linear orthogonal; }
interpolationSchemes { default linear; }
snGradSchemes { default orthogonal; }
`
	tol := num(d.tolerance)
	fvSolution := `solvers
{
    p { solver GAMG; smoother GaussSeidel; tolerance 1e-14; relTol 0.02; }
    pFinal { solver GAMG; smoother GaussSeidel; tolerance 1e-9; relTol 0; }
    U { solver smoothSolver; smoother symGaussSeidel; tolerance 1e-14; relTol 0.05; }
}
SIMPLE
{
    consistent yes;
    nNonOrthogonalCorrectors 0;
    pRefCell 0;
    pRefValue 0;
    residualControl { p ` + tol + `; U ` + tol + `; }
}
PISO { nCorrectors 2; nNonOrthogonalCorrectors 0; pRefCell 0; pRefValue 0; }
relaxationFactors { equations { U 0.9; } }
`
	// Releases disagree on two file names, so both are written; each release
	// reads the one it knows.
	nu := "nu [0 2 -1 0 0 0 0] " + num(d.nu) + ";\n"
	const laminar = "simulationType laminar;\n"
	files := []struct {
		name, class, body string
	}{
		{"system/blockMeshDict", "dictionary", mesh},
		{"system/fvSchemes", "dictionary", fvSchemes},
		{"system/fvSolution", "dictionary", fvSolution},
		{"system/controlDict", "dictionary", d.control(0, 1, d.iterations, d.iterations)},
		{"constant/transportProperties", "dictionary", "transportModel Newtonian;\n" + nu},
		{"constant/physicalProperties", "dictionary", "viscosityModel constant;\n" + nu},
		{"constant/turbulenceProperties", "dictionary", laminar},
		{"constant/momentumTransport", "dictionary", laminar},
		{"0/U", "volVectorField", "dimensions [0 1 -1 0 0 0 0];\ninternalField uniform (" + num(d.start) + " 0 0);\nboundaryField\n{\n" + d.u + "    frontAndBack { type empty; }\n}\n"},
		{"0/p", "volScalarField", "dimensions [0 2 -2 0 0 0 0];\ninternalField uniform 0;\nboundaryField\n{\n" + d.p + "    frontAndBack { type empty; }\n}\n"},
	}
	for _, f := range files {
		if _, err := env.Write(path.Join(dir, f.name), foamFile(f.class, path.Base(f.name), f.body)); err != nil {
			return err
		}
	}
	return nil
}

// control writes controlDict text that runs to end with n steps between
// results. No function objects or libraries are loaded.
func (d deck) control(end, dt float64, steps, every int) string {
	if !d.transient {
		end, dt = float64(steps), 1
	}
	return fmt.Sprintf(`startFrom latestTime;
startTime 0;
stopAt endTime;
endTime %s;
deltaT %s;
writeControl timeStep;
writeInterval %d;
purgeWrite 0;
writeFormat ascii;
writePrecision 12;
writeCompression off;
timeFormat general;
timePrecision 10;
runTimeModifiable false;
`, num(end), num(dt), every)
}

// mesh runs blockMesh and checkMesh and reads the mesh back.
func (d deck) mesh(ctx context.Context, env *op.Env, t *tools.Tool, dir string) (*polyMesh, *meshCheck, error) {
	env.Report(0, "meshing")
	if err := step(ctx, env, t, dir, t.Path, &solverLog{}, caseArgs(dir)...); err != nil {
		return nil, nil, err
	}
	check, err := checkMesh(ctx, env, t, dir)
	if err != nil {
		return nil, nil, err
	}
	if !check.ok() {
		return nil, nil, fmt.Errorf("the generated mesh failed %d of OpenFOAM's checks", check.failed)
	}
	m, err := readMesh(env, dir)
	return m, check, err
}

// steady runs the steady solver until its residuals pass the tolerance or it
// runs out of iterations.
func (d deck) steady(ctx context.Context, env *op.Env, t *tools.Tool, dir string) (*solverLog, error) {
	solver, args, err := steadyArgs(t)
	if err != nil {
		return nil, err
	}
	best := 0.0
	log := &solverLog{onTime: func(l *solverLog) {
		r := l.residual()
		if r > 0 && r < 1 {
			best = max(best, math.Log(r)/math.Log(d.tolerance))
		}
		best = max(best, float64(l.steps)/float64(d.iterations))
		if l.steps%10 == 0 {
			env.Report(0.02+0.93*min(1, best), fmt.Sprintf("iteration %d, residual %.2g", l.steps, r))
		}
	}}
	if err := step(ctx, env, t, dir, solver, log, append(args, caseArgs(dir)...)...); err != nil {
		return log, err
	}
	if log.bad || !finite(log.residual()) {
		return log, fmt.Errorf("the solution diverged after %d iterations", log.steps)
	}
	if !log.ended {
		return log, fmt.Errorf("the solver stopped after %d iterations without finishing", log.steps)
	}
	return log, nil
}

// newest is the last result folder other than the initial fields.
func newest(env *op.Env, dir string) (string, error) {
	list, err := times(env, dir)
	if err != nil {
		return "", err
	}
	if len(list) == 0 || list[len(list)-1] == "0" {
		return "", fmt.Errorf("the solver wrote no results")
	}
	return list[len(list)-1], nil
}

func csvFile(env *op.Env, name string, head []string, cols ...[]float64) error {
	var b strings.Builder
	b.WriteString(strings.Join(head, ",") + "\n")
	for i := range cols[0] {
		for c := range cols {
			if c > 0 {
				b.WriteByte(',')
			}
			b.WriteString(strconv.FormatFloat(cols[c][i], 'g', 9, 64))
		}
		b.WriteByte('\n')
	}
	_, err := env.Write(name, []byte(b.String()))
	return err
}
