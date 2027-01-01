package release

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func titles(a Answer) (out string) {
	for _, c := range a.Earlier {
		out += c.Title
	}
	return out
}

// An earlier commit may still ship after a later one became the candidate, unless
// it was sent back and only the later one has the fix.
func TestJudge_EarlierMayShip(t *testing.T) {
	a := Judge(facts(line("bcd"), verdict("b", true, 1), verdict("c", true, 2), verdict("d", true, 3)))
	want(t, a, "d", "", "")
	assert.Equal(t, "cb", titles(a))

	l := line("bcd")
	l.Commits[2].Keys = l.Commits[1].Keys // d is the fix of c
	a = Judge(facts(l, verdict("b", true, 1), Verdict{TaskKey: "DEMO-C", SHA: sha("c"), At: at(2)},
		Verdict{TaskKey: "DEMO-C", SHA: sha("d"), OK: true, At: at(3)}))
	want(t, a, "d", "", "")
	assert.Equal(t, "b", titles(a), "c was sent back")

	l = line("bcd")
	l.Commits[1].Checks = nil
	a = Judge(facts(l, verdict("b", true, 1), verdict("c", true, 2), verdict("d", true, 3)))
	want(t, a, "d", "", "")
	assert.Equal(t, "b", titles(a), "c has no checks of its own")
}

// uncapped judges 34 commits that may all ship: the candidate and 33 before it.
func uncapped(t *testing.T) (a Answer, newestFirst string) {
	t.Helper()
	const commits = "bcdefghijklmnopqrstuvwxyz123456789"
	var verdicts []Verdict
	for i, c := range commits {
		verdicts = append(verdicts, verdict(string(c), true, i+1))
		if i < len(commits)-1 {
			newestFirst = string(c) + newestFirst
		}
	}
	a = Judge(facts(line(commits), verdicts...))
	want(t, a, "9", "", "")
	return a, newestFirst
}

// A deploy asks about its commit after its build: many merges since do not drop it.
func TestJudge_EarlierHasNoCap(t *testing.T) {
	a, newestFirst := uncapped(t)
	assert.Equal(t, newestFirst, titles(a))
}
