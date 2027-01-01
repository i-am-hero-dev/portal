package tasktier

// gates are the three things a tier can hold back, read as they act:
// Split and no Automerge both stop auto-merge (a split tier forbids it),
// PersonCheck makes a person close the task. They are not interchangeable:
// a tier that stops auto-merge says nothing about who closes the task.
type gates struct{ split, person, noAutomerge bool }

func gatesOf(t Tier) gates {
	return gates{split: t.Split, person: t.PersonCheck, noAutomerge: t.Split || !t.Automerge}
}

// covers says whether g holds back everything o does.
func (g gates) covers(o gates) bool {
	return (g.split || !o.split) && (g.person || !o.person) && (g.noAutomerge || !o.noAutomerge)
}

func (g gates) add(o gates) gates {
	return gates{g.split || o.split, g.person || o.person, g.noAutomerge || o.noAutomerge}
}

// Strictest returns the name of a named tier of the set that holds back
// everything every named tier does: its gates cover the gates of all of them.
// A task that takes it is never gated less than any one of its parts. When
// no named tier covers all the others (for example one part needs a person to
// close and another must be split, and no tier has both) there is no honest
// single answer, so ok is false and the caller must not pick one. When
// several cover, the first in the set wins, so the answer does not depend on
// the order of names. Names not in the set are ignored; ok is false when none
// is in it.
func (s Set) Strictest(names []string) (name string, ok bool) {
	var named []Tier
	var need gates
	for _, t := range s {
		if contains(names, t.Name) {
			named = append(named, t)
			need = need.add(gatesOf(t))
		}
	}
	if len(named) == 0 || !allIn(s, names) {
		return "", false
	}
	for _, t := range named {
		if gatesOf(t).covers(need) {
			return t.Name, true
		}
	}
	return "", false
}

func contains(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

func allIn(s Set, names []string) bool {
	for _, n := range names {
		if _, ok := s.Find(n); !ok {
			return false
		}
	}
	return true
}
