package tasktier

import (
	"slices"
	"time"
)

// AtClose is the tier a task had at the moment it was closed and the version of
// the tier set that tier was given under, read from the history: what changed
// later does not count. No names when it had none.
func AtClose(history []Change, closed time.Time) (names []string, version string) {
	var v Values
	versions := map[string]string{}
	for i := range history {
		c := &history[i]
		if c.At.After(closed) {
			continue
		}
		versions[c.Kind] = c.Version
		switch c.Kind {
		case KindOwner:
			v.Owner = first(c.Names)
		case KindPredicted:
			v.Predicted = first(c.Names)
		case KindActual:
			v.Actual = Actual{State: c.State, Names: c.Names}
		}
	}
	e := Resolve(&v, nil, true)
	return e.Names, versions[e.From]
}

func first(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

// InSet are the names in force without those the set no longer has.
func (e Effective) InSet() []string {
	if !e.Applies {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(e.Names), func(n string) bool { return slices.Contains(e.NotInSet, n) })
}
