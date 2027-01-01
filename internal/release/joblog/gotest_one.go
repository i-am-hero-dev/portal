package joblog

import (
	"slices"
	"strings"

	"iamhero.dev/internal/release/model"
)

// goTest is a failing test while its lines are read.
type goTest struct {
	name, pkg string
	place     string // of the newest message
	plain     []string
	assertion []string // the first one of testify
	open      bool     // the assertion goes on in the next line
	at        int      // the line that says it failed
}

// placed is a failure and the line of the log that says it.
type placed struct {
	model.Failure
	at int
}

// first is the failure that the log says first. failures leaves out the packages that do not
// build once the compiler names a file: that file may be of another package, further on.
func (g *goTests) first() (model.Failure, bool) {
	all := append(g.failures(), g.packages...)
	if len(all) == 0 {
		return model.Failure{}, false
	}
	return slices.MinFunc(all, func(a, b placed) int { return a.at - b.at }).Failure, true
}

// plainly are the failures without their places.
func plainly(all []placed) []model.Failure {
	out := make([]model.Failure, len(all))
	for i := range all {
		out[i] = all[i].Failure
	}
	return out
}

// wordless reports whether no error is known yet, without joining a long one.
func (t *goTest) wordless() bool { return len(t.plain)+len(t.assertion) == 0 }

func (t *goTest) failure() model.Failure {
	name := t.name
	if t.pkg != "" {
		name += " in " + t.pkg
	}
	return model.Failure{Test: name, Error: t.message()}
}

func (t *goTest) message() string {
	if len(t.assertion) > 0 {
		return strings.Join(t.assertion, " ")
	}
	return strings.Join(t.plain, "; ")
}

// line is one of the lines under the name of a failing test.
func (t *goTest) line(l string) {
	if m := goPlace.FindStringSubmatch(l); m != nil {
		t.place, t.open = m[1], false
		if m[2] != "" && len(t.plain) < maxMessages {
			t.plain = append(t.plain, m[1]+": "+m[2])
		}
		return
	}
	if goEnds.MatchString(l) {
		t.open = false
		return
	}
	if m := goField.FindStringSubmatch(l); m != nil {
		switch {
		case m[1] == "Error" && len(t.assertion) == 0:
			t.assertion, t.open = []string{t.place + ": " + m[2]}, true
		case m[1] == "Messages" && len(t.assertion) > 0 && !strings.HasPrefix(t.assertion[len(t.assertion)-1], "("):
			t.assertion = append(t.assertion, "("+m[2]+")")
		}
		return
	}
	if t.open && len(t.assertion) < maxLines {
		t.assertion = append(t.assertion, strings.TrimSpace(l))
	}
}
