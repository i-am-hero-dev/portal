package model

import (
	"strings"

	"iamhero.dev/internal/claudelimits"
)

// MaxProfiles is how many Claude profiles one hello may list.
const MaxProfiles = 20

// MaxProfileName is the longest profile name, in runes.
const MaxProfileName = 40

// Profile is one Claude config folder on the runner's machine, as the hub
// sees it: the name the owner gave it and whether its folder is there. The
// folder's path never leaves the machine. The name is text from the machine:
// cleaned and clipped before it is stored and shown only through templ.
//
// The account fields say who is signed in there, masked: Login is "in" or
// "out" ("" when the runner could not tell), Email is masked (see MaskEmail),
// Org and Plan are what Claude reports. The raw e-mail, the account and
// organisation ids and every token stay on the machine.
type Profile struct {
	Name   string `bson:"name"   json:"name"`
	Exists bool   `bson:"exists" json:"exists"`
	Login  string `bson:"login,omitempty" json:"login,omitempty"`
	Email  string `bson:"email,omitempty" json:"email,omitempty"`
	Org    string `bson:"org,omitempty"   json:"org,omitempty"`
	Plan   string `bson:"plan,omitempty"  json:"plan,omitempty"`
	// Default marks the login a session starts on when the owner does not
	// pick one: the runner's own default (see `iamhero profile default`).
	Default bool `bson:"default,omitempty" json:"default,omitempty"`
	// Limits is how much of the login's weekly and 5-hour limit is used, or why
	// that is unknown; nil from a runner that does not report it. The hub
	// cleans it with its own clock on hello (Limits.Clean).
	Limits *claudelimits.Limits `bson:"limits,omitempty" json:"limits,omitempty"`
}

// Login states of a profile.
const (
	LoginIn  = "in"
	LoginOut = "out"
)

// CleanProfiles repairs the names (see Machine.Clean), clips them to
// MaxProfileName runes and drops entries left with no name.
func CleanProfiles(in []Profile) []Profile {
	var out []Profile
	for _, p := range in {
		name := []rune(cleanText(p.Name))
		if len(name) > MaxProfileName {
			name = name[:MaxProfileName]
		}
		if n := strings.TrimSpace(string(name)); n != "" {
			login := p.Login
			if login != LoginIn && login != LoginOut {
				login = ""
			}
			// A raw e-mail must never be stored or shown, whatever the runner
			// sent (an old or modified one): every address is masked again,
			// also inside the organisation name, which Claude may build from
			// the e-mail ("alice@example.com's Organization").
			out = append(out, Profile{Name: n, Exists: p.Exists, Login: login, Default: p.Default,
				Email: MaskEmails(cleanText(p.Email)), Org: MaskEmails(cleanText(p.Org)), Plan: cleanText(p.Plan), Limits: p.Limits})
		}
	}
	return out
}
