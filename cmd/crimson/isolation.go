package main

import (
	"fmt"

	"github.com/apv022/crimson/internal/sandbox"
)

// checkIsolation prints what a program inside each kind of isolation managed
// to do. It fails unless solvers here run in one that held.
func checkIsolation(call func(string, map[string]any, any) error, asJSON bool) error {
	var out struct {
		Isolation string           `json:"isolation"`
		Tests     []sandbox.Tested `json:"tests"`
	}
	if err := call("check_isolation", nil, &out); err != nil {
		return err
	}
	good := false
	for _, t := range out.Tests {
		good = good || t.Used && t.OK
	}
	if asJSON {
		printJSON(out)
	} else {
		fmt.Println("Isolation in use:", out.Isolation)
		for _, t := range out.Tests {
			state := "holds"
			if !t.OK {
				state = "does not work here"
				if len(t.Checks) > 0 {
					state = "FAILED"
				}
			}
			fmt.Printf("\n%s: %s\n", t.Isolation, state)
			if t.Problem != "" {
				fmt.Println("  " + t.Problem)
			}
			var rows [][]string
			for _, c := range t.Checks {
				mark := "ok"
				if !c.OK {
					mark = "FAILED"
				}
				rows = append(rows, []string{"  " + mark, c.Name, c.Detail})
			}
			table(rows)
		}
	}
	if !good {
		return &exitErr{exitFailed, "solvers are not isolated on this computer"}
	}
	return nil
}
