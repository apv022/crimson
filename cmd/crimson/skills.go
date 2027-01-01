package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/apv022/crimson/internal/actions"
)

const skillsUsage = `crimson skills [list]                      what each skill is for
  crimson skills show NAME                   print one
  crimson skills install DIR [NAME ...]      write them as folders DIR/NAME/SKILL.md
      --replace                              also where DIR holds another text`

// cmdSkills lists, prints or writes out the agent skills in this binary. It
// needs no server and no project.
func cmdSkills(words []string) error {
	fl := flag.NewFlagSet("skills", flag.ContinueOnError)
	replace := fl.Bool("replace", false, "overwrite skills that differ")
	asJSON := fl.Bool("json", false, "print JSON")
	pos, err := flags(fl, words)
	if err != nil {
		return err
	}
	list, err := actions.Skills()
	if err != nil {
		return err
	}
	switch {
	case len(pos) == 0 || pos[0] == "list" && len(pos) == 1:
		if *asJSON {
			printJSON(list)
			return nil
		}
		for _, s := range list {
			fmt.Printf("%s\n    %s\n", s.Name, s.Description)
		}
		return nil
	case pos[0] == "show" && len(pos) == 2:
		text, err := actions.SkillText(pos[1])
		if err != nil {
			return err
		}
		fmt.Print(text)
		return nil
	case pos[0] == "install" && len(pos) >= 2:
		names := pos[2:]
		if len(names) == 0 {
			for _, s := range list {
				names = append(names, s.Name)
			}
		}
		return installSkills(pos[1], names, *replace)
	}
	return usageError("%s", skillsUsage)
}

func installSkills(dir string, names []string, replace bool) error {
	texts := map[string]string{}
	var changed []string
	for _, n := range names {
		text, err := actions.SkillText(n)
		if err != nil {
			return err
		}
		old, err := os.ReadFile(filepath.Join(dir, n, "SKILL.md"))
		switch {
		case err == nil && string(old) != text:
			changed = append(changed, n)
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return err
		}
		texts[n] = text
	}
	// Someone may have edited theirs, or have a skill of the same name.
	if len(changed) > 0 && !replace {
		return fmt.Errorf("%s holds another text for %v; add --replace to overwrite it. Nothing was written", dir, changed)
	}
	for _, n := range names {
		folder := filepath.Join(dir, n)
		if err := os.MkdirAll(folder, 0o755); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(folder, ".skill-*")
		if err != nil {
			return err
		}
		_, err = tmp.WriteString(texts[n])
		err = errors.Join(err, tmp.Chmod(0o644), tmp.Close())
		if err == nil {
			err = os.Rename(tmp.Name(), filepath.Join(folder, "SKILL.md"))
		}
		if err != nil {
			_ = os.Remove(tmp.Name())
			return err
		}
		state := "written"
		if slices.Contains(changed, n) {
			state = "replaced"
		}
		fmt.Printf("%s  %s\n", state, filepath.Join(folder, "SKILL.md"))
	}
	return nil
}
