package runnercli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ProfileAdd names the Claude config folder dir so the runner reports it. The
// folder must exist; its path stays in the runner config.
func ProfileAdd(w io.Writer, dir, name string) error {
	if err := ValidProfileName(name); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("home dir: %w", err)
	}
	abs, err := filepath.Abs(expandHome(dir, home))
	if err != nil {
		return fmt.Errorf("path: %w", err)
	}
	if st, serr := os.Stat(abs); serr != nil || !st.IsDir() {
		return fmt.Errorf("%s is not a folder", abs)
	}
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}
	for _, e := range cfg.Profiles {
		switch {
		case strings.EqualFold(e.Name, name):
			return fmt.Errorf("a profile named %q already exists: remove it first", e.Name)
		case filepath.Clean(e.Dir) == abs:
			return fmt.Errorf("that folder is already the profile %q", e.Name)
		}
	}
	cfg.Profiles = append(cfg.Profiles, ProfileEntry{Name: name, Dir: abs})
	if err := SaveConfig(cfg); err != nil {
		return err
	}
	fmt.Fprintf(w, "profile %s → %s\n", name, abs)
	return nil
}

// ProfileRemove forgets a named profile. The folder itself is not touched.
func ProfileRemove(w io.Writer, name string) error {
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}
	kept := cfg.Profiles[:0:0]
	for _, e := range cfg.Profiles {
		if !strings.EqualFold(e.Name, name) {
			kept = append(kept, e)
		}
	}
	if len(kept) == len(cfg.Profiles) {
		return fmt.Errorf("no profile named %q: iamhero profile list", name)
	}
	cfg.Profiles = kept
	if strings.EqualFold(cfg.DefaultProfile, name) {
		cfg.DefaultProfile = "" // the default must not point at a profile that is gone
	}
	if err := SaveConfig(cfg); err != nil {
		return err
	}
	fmt.Fprintf(w, "removed profile %s (its folder is untouched)\n", name)
	return nil
}

// ProfileList prints the profiles of this machine, with their folders (this
// output stays on the machine) and whether each was added or found.
func ProfileList(w io.Writer) error {
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("home dir: %w", err)
	}
	ps := cfg.ClaudeProfiles(os.Getenv, home)
	for _, p := range ps {
		how := "added"
		if p.Found {
			how = "found"
		}
		state := ""
		if st, serr := os.Stat(p.Dir); serr != nil || !st.IsDir() {
			state = "  (folder is gone)"
		}
		fmt.Fprintf(w, "%-24s %-6s %s%s\n", p.Name, how, p.Dir, state)
	}
	if len(ps) == 0 {
		fmt.Fprintln(w, "no Claude profiles: iamhero profile add <config folder> --name <name>")
	}
	return nil
}
