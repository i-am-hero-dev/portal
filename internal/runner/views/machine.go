package views

import (
	"strings"

	"iamhero.dev/internal/runner/model"
)

// machineLine is the one line under a runner's name that says which computer
// it is: "on <computer> as <user> · <model> · <OS>". Missing parts are left
// out; an older runner that sent nothing gets "" and no line at all. The text
// came from the machine, so the caller renders it through templ (escaped).
func machineLine(m model.Machine) string {
	var parts []string
	switch {
	case m.Computer != "" && m.User != "":
		parts = append(parts, "on "+m.Computer+" as "+m.User)
	case m.Computer != "":
		parts = append(parts, "on "+m.Computer)
	case m.User != "":
		parts = append(parts, "as "+m.User)
	}
	for _, p := range []string{m.Model, m.OS} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " · ")
}

// profileLabel is a profile chip's text: the name, marked "default" for the
// login sessions start on without a pick, and when its folder is gone. The name came from the machine: the caller renders it through templ.
func profileLabel(p model.Profile) string {
	label := p.Name
	if p.Default {
		label += " · default"
	}
	if !p.Exists {
		label += " · folder gone"
	}
	return label
}

func profileChip(p model.Profile) string {
	if !p.Exists {
		return checkChip(model.CheckWarn)
	}
	return "t-c-gray"
}

func profileTitle(p model.Profile) string {
	if !p.Exists {
		return "A Claude profile whose folder is gone from the computer"
	}
	return "A Claude profile (config folder) on the computer"
}

// accountLine says who is signed in to a profile: "<masked e-mail> · <plan> ·
// <organisation>", "not signed in", or "" when the runner could not tell. The
// parts came from the machine: the caller renders the line through templ.
func accountLine(p model.Profile) string {
	switch p.Login {
	case model.LoginOut:
		return "not signed in"
	case model.LoginIn:
		var parts []string
		for _, s := range []string{p.Email, p.Plan, p.Org} {
			if s != "" {
				parts = append(parts, s)
			}
		}
		if len(parts) == 0 {
			return "signed in"
		}
		return strings.Join(parts, " · ")
	}
	return ""
}
