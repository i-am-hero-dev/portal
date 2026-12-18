package runnercli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// builtinLoginDir is the folder Claude itself uses when nothing is chosen:
// CLAUDE_CONFIG_DIR, else ~/.claude. "" when there is no home to look under.
func builtinLoginDir(getenv func(string) string, home string) string {
	if d := getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return expandHome(d, home)
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".claude")
}

// defaultProfileName is the name hello marks as the default: the one the
// owner set, else the listed profile that is the folder Claude uses on its
// own. "" when neither is listed.
func (c *Config) defaultProfileName(ps []ClaudeProfile, getenv func(string) string, home string) string {
	if c.DefaultProfile != "" {
		return c.DefaultProfile
	}
	dir := builtinLoginDir(getenv, home)
	for _, p := range ps {
		if dir != "" && filepath.Clean(p.Dir) == filepath.Clean(dir) {
			return p.Name
		}
	}
	return ""
}

// LoginDir resolves the Claude config folder a session starts on. name is
// the login picked for this start, "" for the default. A login this machine
// does not have, or whose folder is gone, is an error that names the profile
// and never a path (the text goes to the hub and is shown to the owner); the
// caller refuses the start, nothing falls back to another login.
func (c *Config) LoginDir(getenv func(string) string, home, name string) (string, error) {
	if name == "" {
		name = c.DefaultProfile
	}
	if name == "" {
		dir := builtinLoginDir(getenv, home)
		if st, err := os.Stat(dir); dir == "" || err != nil || !st.IsDir() {
			return "", errors.New("the default Claude folder (CLAUDE_CONFIG_DIR or ~/.claude) is gone on this machine")
		}
		return dir, nil
	}
	for _, p := range c.ClaudeProfiles(getenv, home) {
		if !strings.EqualFold(p.Name, name) {
			continue
		}
		if st, err := os.Stat(p.Dir); err != nil || !st.IsDir() {
			return "", fmt.Errorf("the folder of the Claude profile %q is gone on this machine", p.Name)
		}
		return p.Dir, nil
	}
	return "", fmt.Errorf("this machine has no Claude profile named %q", name)
}

// loginArgv is the prefix that starts a command on the login in dir: with
// `env`, because herdr starts it in a terminal of its own that does not
// share this process's environment. The variable is first removed, then set
// only for a folder that is not ~/.claude (see authEnv: Claude answers "not
// logged in" when it is set to its default folder).
func loginArgv(dir, home string) []string {
	return append([]string{"env", "-u", "CLAUDE_CONFIG_DIR"}, authEnv(nil, dir, home)...)
}
