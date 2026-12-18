package views

import "iamhero.dev/internal/runner/model"

// LoginChoice is one option of the login picker on the run line: a Claude
// profile a machine reported, whose folder is there.
type LoginChoice struct {
	// Value is "<runner id>:<profile name>", what the form sends: a login
	// belongs to a machine, so the pick also says which machine it is for.
	Value string
	// Machine is the runner id the login belongs to: the picker offers only
	// the chosen machine's logins once a machine is chosen.
	Machine string
	// Label is what the option shows: the machine (when there are several),
	// the profile and who is signed in, masked (e-mail and plan). Runner-written text: it goes
	// through templ escaping only.
	Label string
	// Short is the label without the machine name: shown once a machine is
	// chosen, so a narrow picker keeps the account part that tells logins apart.
	Short string
}

// LoginChoices lists the logins of the machines that can be picked for one
// start. Empty when no machine reports more than one login in all: there is
// nothing to choose between then.
func LoginChoices(ms []Machine) []LoginChoice {
	var out []LoginChoice
	for _, m := range ms {
		for _, p := range m.Profiles {
			if !p.Exists {
				continue
			}
			short := p.Name
			if a := shortAccount(p); a != "" {
				short += " · " + a
			}
			label := short
			if len(ms) > 1 {
				label = m.Name + " · " + short
			}
			out = append(out, LoginChoice{Value: m.ID + ":" + p.Name, Machine: m.ID, Label: label, Short: short})
		}
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// shownAt is the option text once a machine is chosen (or not).
func (l LoginChoice) shownAt(chosenMachine string) string {
	if chosenMachine != "" {
		return l.Short
	}
	return l.Label
}

// offAt says whether the option starts disabled and hidden: a machine is
// chosen and the login is another machine's. The page script does the same
// when the machine select changes.
func (l LoginChoice) offAt(chosenMachine string) bool {
	return chosenMachine != "" && l.Machine != chosenMachine
}

// shortAccount is accountLine without the organisation (which can be long
// and sits on the run line): the option of a picker stays narrow.
func shortAccount(p model.Profile) string {
	if p.Login != model.LoginIn {
		return accountLine(p)
	}
	p.Org = ""
	return accountLine(p)
}

// loginLine says which login a hands-on run started on: "login <name> ·
// <masked account>". The run's own pick wins, else the default the machine
// reported. "" for other modes and when nothing is known.
func loginLine(r *model.Run, ms []Machine) string {
	if r.Mode != model.ModeHandsOn {
		return ""
	}
	id := ""
	switch {
	case r.RunnerID != nil:
		id = r.RunnerID.Hex()
	case r.PinnedRunnerID != nil:
		id = r.PinnedRunnerID.Hex()
	}
	for _, m := range ms {
		if m.ID != id {
			continue
		}
		for _, p := range m.Profiles {
			if p.Name == r.Profile || (r.Profile == "" && p.Default) {
				return joinLogin(p)
			}
		}
	}
	if r.Profile != "" {
		return "login " + r.Profile
	}
	return ""
}

func joinLogin(p model.Profile) string {
	if a := shortAccount(p); a != "" {
		return "login " + p.Name + " · " + a
	}
	return "login " + p.Name
}
