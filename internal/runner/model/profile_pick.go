package model

import (
	"fmt"
	"regexp"
)

// ProfileNameRe is what a profile name looks like: short and plain, the same
// rule `iamhero profile add` applies on the machine.
var ProfileNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,39}$`)

// ProfileNamed returns the profile the runner reported under name, or nil.
func (s *Status) ProfileNamed(name string) *Profile {
	for i := range s.Profiles {
		if s.Profiles[i].Name == name {
			return &s.Profiles[i]
		}
	}
	return nil
}

// CheckProfile says whether a start on the login called name can go to this
// runner, judging by what it last reported: an error names the reason. ""
// means the runner's own default: refused when the runner reported a default
// profile whose folder is gone (a default that is no listed profile, such as
// a missing ~/.claude, the runner itself refuses when the run starts). A
// runner that has not reported profiles yet (an old version) is trusted: it
// refuses the start itself.
func (r *Runner) CheckProfile(name string) error {
	if len(r.Status.Profiles) == 0 {
		return nil
	}
	if name == "" {
		for _, d := range r.Status.Profiles {
			if d.Default && !d.Exists {
				return fmt.Errorf("the folder of the default Claude profile %q is gone on %s", d.Name, r.Name)
			}
		}
		return nil
	}
	p := r.Status.ProfileNamed(name)
	switch {
	case p == nil:
		return fmt.Errorf("%s has no Claude profile named %q", r.Name, name)
	case !p.Exists:
		return fmt.Errorf("the folder of the Claude profile %q is gone on %s", name, r.Name)
	}
	return nil
}
