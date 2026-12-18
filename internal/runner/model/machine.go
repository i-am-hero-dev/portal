package model

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxMachineText is the longest a machine identity field may be, in runes.
const MaxMachineText = 100

// Machine says which computer a runner is, so two runners with the same name
// (or two on one machine) can be told apart on the runners page. Every field
// is text the machine supplied: it is cleaned and clipped before it is stored
// and shown only through templ (escaped). Any field may be empty: an older
// runner sends none, and a machine that cannot tell leaves it out.
type Machine struct {
	// Computer is the name the owner gave the computer (the computer name on
	// macOS, the host name on Linux).
	Computer string `bson:"computer,omitempty" json:"computer,omitempty"`
	// User is the operating-system account the runner runs as.
	User string `bson:"user,omitempty" json:"user,omitempty"`
	// Model is the hardware, for example "Mac Studio (Apple M2 Ultra)".
	Model string `bson:"model,omitempty" json:"model,omitempty"`
	// OS is the system and its version, for example "macOS 15.2".
	OS string `bson:"os,omitempty" json:"os,omitempty"`
}

// Clean returns the identity with control and invisible characters replaced
// by spaces, runs of spaces folded, and each field clipped to MaxMachineText
// runes. A bad value is repaired, not refused: a hello with an odd computer
// name must still be accepted, or the runner would never come online.
func (m Machine) Clean() Machine {
	return Machine{Computer: cleanText(m.Computer), User: cleanText(m.User), Model: cleanText(m.Model), OS: cleanText(m.OS)}
}

// IsZero reports whether nothing was reported.
func (m Machine) IsZero() bool { return m == Machine{} }

func cleanText(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return ' ' // includes bidi overrides, which could disguise a name on the page
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > MaxMachineText {
		s = string([]rune(s)[:MaxMachineText])
	}
	return s
}
