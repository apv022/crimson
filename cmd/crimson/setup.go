package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/apv022/crimson/internal/packs"
)

// cmdSetup unpacks the solver packs, for the installer and for people. Agents
// use the pack actions.
func cmdSetup(ctx context.Context, args []string) error {
	fl := flag.NewFlagSet("setup", flag.ContinueOnError)
	from := fl.String("packs", "", "folder that holds the .pack files (default: packs beside the program)")
	only := fl.String("only", "", "packs to unpack, separated by commas (default: all that are there)")
	repair := fl.Bool("repair", false, "write the files of installed packs again")
	keep := fl.Bool("keep-old", false, "keep the versions that are no longer used")
	check := fl.Bool("check", false, "only see whether the packs can be used here")
	list := fl.Bool("list", false, "list the packs and stop")
	if pos, err := flags(fl, args); err != nil {
		return err
	} else if len(pos) > 0 {
		return usageError("crimson setup takes no %q; choose packs with --only", pos[0])
	}
	s := packs.Open()
	if *list {
		for _, p := range s.Statuses() {
			fmt.Printf("%-10s %-10s %6d MB  %s\n", p.Name, p.State, p.Unpacked/1e6, p.Title)
		}
		return nil
	}
	names := s.Here(*from)
	if *only != "" {
		names = strings.Split(*only, ",")
	}
	if len(names) == 0 {
		return fmt.Errorf("there are no pack files here; name their folder with --packs")
	}
	bad, err := s.Check(names, *from)
	for _, n := range names {
		if bad[n] != nil {
			fmt.Fprintf(os.Stderr, "The %s pack cannot be used here: %v\n", n, bad[n])
		}
	}
	if err != nil {
		return err
	}
	if bad["core"] != nil {
		return errors.New("the core pack is the one that Crimson needs")
	}
	if *check {
		return nil
	}
	names = slices.DeleteFunc(names, func(n string) bool { return bad[n] != nil })
	terminal := false
	if st, err := os.Stderr.Stat(); err == nil {
		terminal = st.Mode()&os.ModeCharDevice != 0
	}
	shown := ""
	res, err := s.Install(ctx, names, packs.Options{From: *from, Repair: *repair, Report: func(p packs.Step) {
		switch line := p.Pack + ": " + p.Phase; {
		case terminal:
			fmt.Fprintf(os.Stderr, "\r\033[K%s %3.0f%%", line, p.Done*100)
		case line != shown:
			fmt.Fprintln(os.Stderr, line)
			shown = line
		}
	}})
	if terminal {
		fmt.Fprint(os.Stderr, "\r\033[K")
	}
	if res != nil && len(res.Installed) > 0 {
		fmt.Println("Installed:", strings.Join(res.Installed, ", "))
	}
	if res != nil && len(res.Unchanged) > 0 {
		fmt.Println("Already there:", strings.Join(res.Unchanged, ", "))
	}
	if err != nil {
		return err
	}
	fmt.Println("The solvers are in", s.Dir)
	if !*keep {
		if gone, err := s.Prune(); err != nil {
			return err
		} else if len(gone) > 0 {
			fmt.Println("Removed old versions:", strings.Join(gone, ", "))
		}
	}
	return nil
}
