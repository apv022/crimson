package cfd

import (
	"context"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/tools"
)

// meshCheck is what checkMesh found. checkMesh exits 0 even when a check
// fails, so its text is the only verdict.
type meshCheck struct {
	solverLog
	cells, faces, points int
	nonOrtho, skew       float64
	aspect               float64
	passed               bool
	failed               int
	problems             []string
}

func (c *meshCheck) ok() bool { return c.passed && c.failed == 0 }

var (
	countRe  = regexp.MustCompile(`^\s+(points|faces|cells):\s+(\d+)`)
	orthoRe  = regexp.MustCompile(`non-orthogonality Max: (\S+)`)
	skewRe   = regexp.MustCompile(`[Mm]ax skewness = ([-+0-9.eE]+)`)
	aspectRe = regexp.MustCompile(`[Mm]ax(?:imum)? aspect ratio(?: =|:)? ?=? ?([-+0-9.eE]+)`)
	failedRe = regexp.MustCompile(`Failed (\d+) mesh checks`)
)

var _ io.Writer = (*meshCheck)(nil)

// Write implements io.Writer.
func (c *meshCheck) Write(p []byte) (int, error) {
	for _, s := range strings.Split(strings.TrimSuffix(string(p), "\n"), "\n") {
		c.parse(s)
		c.solverLog.line(s)
	}
	return len(p), nil
}

func (c *meshCheck) parse(s string) {
	number := func(re *regexp.Regexp, to *float64) {
		if m := re.FindStringSubmatch(s); m != nil {
			*to, _ = strconv.ParseFloat(strings.TrimRight(m[1], ".,"), 64)
		}
	}
	number(orthoRe, &c.nonOrtho)
	number(skewRe, &c.skew)
	number(aspectRe, &c.aspect)
	if m := countRe.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[2])
		switch m[1] {
		case "points":
			c.points = n
		case "faces":
			c.faces = n
		case "cells":
			c.cells = n
		}
	}
	if strings.HasPrefix(s, "Mesh OK") {
		c.passed = true
	}
	if m := failedRe.FindStringSubmatch(s); m != nil {
		c.failed, _ = strconv.Atoi(m[1])
	}
	if strings.HasPrefix(strings.TrimSpace(s), "***") && len(c.problems) < 20 {
		c.problems = append(c.problems, strings.Trim(strings.TrimSpace(s), "* "))
	}
}

func checkMesh(ctx context.Context, env *op.Env, t *tools.Tool, dir string) (*meshCheck, error) {
	p := program(t, "checkMesh")
	if p == "" {
		return nil, errors.New("this OpenFOAM has no checkMesh program")
	}
	c := &meshCheck{}
	if err := stepTo(ctx, env, t, dir, p, &c.solverLog, c, caseArgs(dir)...); err != nil {
		return c, err
	}
	if !c.passed && c.failed == 0 {
		return c, errors.New("checkMesh gave no verdict")
	}
	return c, nil
}

func (c *meshCheck) table() op.View {
	verdict := "mesh OK"
	if !c.ok() {
		verdict = "failed " + strconv.Itoa(c.failed) + " checks"
	}
	return op.TableView("Mesh check", []op.Column{{Name: "quantity"}, {Name: "value"}}, [][]any{
		{"cells", c.cells}, {"faces", c.faces}, {"points", c.points},
		{"largest aspect ratio", c.aspect}, {"largest non-orthogonality (deg)", c.nonOrtho}, {"largest skewness", c.skew},
		{"checkMesh verdict", verdict},
	})
}
