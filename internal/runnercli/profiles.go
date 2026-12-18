package runnercli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"iamhero.dev/internal/runner/model"
)

// ProfileEntry is a Claude config folder the owner named. The path is local:
// it is kept in the runner config and never sent to the hub.
type ProfileEntry struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
}

// ClaudeProfile is a profile in use: a named one from the config, or one the
// runner found on its own.
type ClaudeProfile struct {
	Name string
	Dir  string
	// Found is true for a profile the runner discovered (not added by name).
	Found bool
}

// Names the runner gives the folders it finds itself.
const (
	defaultProfileName = "default"
	envProfileName     = "CLAUDE_CONFIG_DIR"
)

var profileNameRe = model.ProfileNameRe

// ClaudeProfiles lists the profiles of this machine: the ones the owner
// added, plus the folders the runner finds itself (~/.claude and
// $CLAUDE_CONFIG_DIR) that exist and are not already added under a name. A
// found folder that does not exist is not a profile: nothing is signed in
// there, and a fresh machine has none.
func (c *Config) ClaudeProfiles(getenv func(string) string, home string) []ClaudeProfile {
	var out []ClaudeProfile
	seen := map[string]bool{}
	for _, e := range c.Profiles {
		out = append(out, ClaudeProfile{Name: e.Name, Dir: e.Dir})
		seen[filepath.Clean(e.Dir)] = true
	}
	var found []ClaudeProfile
	if home != "" { // no home: nothing to look under
		found = append(found, ClaudeProfile{Name: defaultProfileName, Dir: filepath.Join(home, ".claude")})
	}
	if d := getenv("CLAUDE_CONFIG_DIR"); d != "" {
		found = append(found, ClaudeProfile{Name: envProfileName, Dir: expandHome(d, home)})
	}
	for _, f := range found {
		f.Found = true
		if st, err := os.Stat(f.Dir); err != nil || !st.IsDir() || seen[filepath.Clean(f.Dir)] || nameTaken(out, f.Name) {
			continue
		}
		seen[filepath.Clean(f.Dir)] = true
		out = append(out, f)
	}
	return out
}

func nameTaken(ps []ClaudeProfile, name string) bool {
	for _, p := range ps {
		if strings.EqualFold(p.Name, name) {
			return true
		}
	}
	return false
}

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return p
}

// Status is what hello says about the profiles: name, whether the folder is
// there and, for a folder that is, who is signed in (masked). No path, no
// account id, no token.
func (r *ProfileReader) Status(ctx context.Context, cfg *Config, getenv func(string) string, home string) []model.Profile {
	ps := cfg.ClaudeProfiles(getenv, home)
	def := cfg.defaultProfileName(ps, getenv, home)
	out := make([]model.Profile, 0, len(ps))
	for _, p := range ps {
		st, err := os.Stat(p.Dir)
		prof := model.Profile{Name: p.Name, Exists: err == nil && st.IsDir(), Default: p.Name == def}
		if prof.Exists {
			a := r.account(ctx, p.Dir)
			prof.Login, prof.Email, prof.Org, prof.Plan = a.login, a.email, a.org, a.plan
		}
		if r.limits != nil {
			prof.Limits = r.limits.For(p.Dir, home)
		}
		out = append(out, prof)
	}
	return out
}

// Doctor warns about a profile whose folder is gone, and about two profiles
// signed in to the same account (the second one adds no room to the limits).
// The lines name the profiles, never a path or an address: they are shown on
// the hub.
func (r *ProfileReader) Doctor(ctx context.Context, cfg *Config, getenv func(string) string, home string) []model.Check {
	var out []model.Check
	byIdentity := map[string]string{}
	for _, p := range cfg.ClaudeProfiles(getenv, home) {
		st, err := os.Stat(p.Dir)
		if err != nil || !st.IsDir() {
			out = append(out, model.Check{
				Name: "claude profile " + p.Name, Level: model.CheckWarn, Detail: "its folder is gone",
				Fix: "restore the folder, or run: iamhero profile remove " + quoteArg(p.Name),
			})
			continue
		}
		a := r.account(ctx, p.Dir)
		if a.identity == "" {
			continue
		}
		if first, dup := byIdentity[a.identity]; dup {
			out = append(out, model.Check{
				Name: "claude profile " + p.Name, Level: model.CheckWarn,
				Detail: "signed in to the same account as the profile " + first,
				Fix:    "sign one of them in to another account (claude /login with that profile's CLAUDE_CONFIG_DIR), or remove one: iamhero profile remove " + quoteArg(p.Name),
			})
			continue
		}
		byIdentity[a.identity] = p.Name
	}
	return out
}

func quoteArg(s string) string {
	if strings.ContainsAny(s, " ") {
		return `"` + s + `"`
	}
	return s
}

// ValidProfileName accepts a short plain name.
func ValidProfileName(n string) error {
	if !profileNameRe.MatchString(n) {
		return fmt.Errorf("profile name must be 1 to 40 letters, digits, spaces, dots, dashes or underscores, got %q", n)
	}
	return nil
}

// homeDir is the user's home, "" when unknown (the found profiles are then
// looked up under ".claude" of the working folder, which does not exist).
func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return h
}
