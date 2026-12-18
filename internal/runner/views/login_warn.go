package views

import (
	"fmt"
	"math"
	"strings"
	"time"

	"iamhero.dev/internal/claudelimits"
	"iamhero.dev/internal/runner/model"
)

// The use at which the start screen warns about a login. Constants for now:
// the owner cannot change them yet.
const (
	StartWarnFiveHour = 95.0 // percent of the 5-hour window
	StartWarnWeekly   = 98.0 // percent of the weekly window
)

// Kinds of a login warning.
const (
	WarnNear    = "near"    // a fresh reading at or above a threshold
	WarnUnknown = "unknown" // no fresh number: never shown as safe
)

// LoginAlt is a login of the same machine that still has room: one click on
// the picker.
type LoginAlt struct {
	Value string // the picker's value, "<runner id>:<profile>"
	Text  string // "use work (20% weekly, 5% 5-hour)"
}

// LoginWarning is what the start screen says about one login. Key is the
// picker value it belongs to ("" = the machine's default login, shown when
// nothing is picked); the page shows the warning of the selected option.
//
// Machine is set on a default-login warning (Key ""): which machine's default
// it is. With "any machine" chosen the start may land on any of them, so each
// machine whose default login is near its limit or unknown gets its own
// warning, named in the text; picking a machine shows only that one's.
type LoginWarning struct {
	Key, Kind, Text string
	Machine         string
	Alts            []LoginAlt
}

// hiddenAt says whether the warning starts hidden on the page: a login's own
// warning until that login is picked, a default-login warning of a machine
// other than the chosen one.
func (w LoginWarning) hiddenAt(chosenMachine string) bool {
	if w.Key != "" {
		return true
	}
	return w.Machine != "" && chosenMachine != "" && w.Machine != chosenMachine
}

// LoginWarnings builds the warning of every login that needs one: near its
// limit, or with no fresh reading. A login with a fresh reading under both
// thresholds has none. The numbers were cleaned by the hub; the text is
// built here from them and from the profile name (machine-written, escaped
// by templ).
func LoginWarnings(ms []Machine, now time.Time) []LoginWarning {
	var out []LoginWarning
	for _, m := range ms {
		for _, p := range m.Profiles {
			if !p.Exists {
				continue
			}
			kind, text := assessLogin(p, now)
			if kind == "" {
				continue
			}
			alts := loginAlts(m, p, now)
			out = append(out, LoginWarning{Key: m.ID + ":" + p.Name, Kind: kind, Text: text, Alts: alts})
			// The machine's default is what a start with no pick uses. Every
			// machine that may take the start gets its warning under the empty
			// key; with several machines the text names which one.
			if p.Default {
				dt := text
				if len(ms) > 1 {
					dt = "on " + m.Name + ", " + text
				}
				out = append(out, LoginWarning{Key: "", Kind: kind, Text: dt, Machine: m.ID, Alts: alts})
			}
		}
	}
	return out
}

// assessLogin returns "" when the login has a fresh reading under both
// thresholds, WarnNear with the words when a window is at or above its
// threshold, else WarnUnknown with why the use is not known.
func assessLogin(p model.Profile, now time.Time) (kind, text string) {
	l := p.Limits
	if l == nil {
		return WarnUnknown, p.Name + ": use unknown (this runner does not report it)"
	}
	var near, unknown []string
	for _, w := range []struct {
		name string
		win  claudelimits.Window
		max  float64
	}{{"weekly", l.Weekly, StartWarnWeekly}, {"5-hour", l.FiveHour, StartWarnFiveHour}} {
		switch {
		case !w.win.Known():
			unknown = append(unknown, w.name+" "+strings.ToLower(unknownWords(l)))
		case claudelimits.StaleAt(w.win.At, now):
			unknown = append(unknown, w.name+" reading "+ageWords(now.Sub(w.win.At)))
		case *w.win.Used >= w.max:
			s := fmt.Sprintf("%d%% %s", int(math.Round(*w.win.Used)), w.name)
			if w.win.ResetsAt != nil {
				s += ", resets " + resetWords(*w.win.ResetsAt, now)
			}
			near = append(near, s)
		}
	}
	switch {
	case len(near) > 0:
		return WarnNear, p.Name + " at " + strings.Join(near, "; at ")
	case len(unknown) > 0:
		return WarnUnknown, p.Name + ": use unknown (" + strings.Join(unknown, "; ") + ")"
	}
	return "", ""
}

// loginAlts lists the other logins of the machine with room: both windows
// known, fresh and under their thresholds. An unknown window is not room.
func loginAlts(m Machine, not model.Profile, now time.Time) []LoginAlt {
	var out []LoginAlt
	for _, p := range m.Profiles {
		if p.Name == not.Name || !p.Exists || p.Limits == nil {
			continue
		}
		l := p.Limits
		if !fresh(l.Weekly, now) || !fresh(l.FiveHour, now) || *l.Weekly.Used >= StartWarnWeekly || *l.FiveHour.Used >= StartWarnFiveHour {
			continue
		}
		out = append(out, LoginAlt{
			Value: m.ID + ":" + p.Name,
			Text:  fmt.Sprintf("use %s (%d%% weekly, %d%% 5-hour)", p.Name, int(math.Round(*l.Weekly.Used)), int(math.Round(*l.FiveHour.Used))),
		})
	}
	return out
}

func fresh(w claudelimits.Window, now time.Time) bool {
	return w.Known() && !claudelimits.StaleAt(w.At, now)
}

// LoginWarnings are the warnings of the machines' logins for the run line.
func (d *RunsData) LoginWarnings() []LoginWarning { return LoginWarnings(d.Machines, d.Now) }
