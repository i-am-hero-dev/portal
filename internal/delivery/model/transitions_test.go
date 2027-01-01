package model

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// The tables of docs/delivery-states.md: each transition in each state.

const (
	refused = "–"
	repo    = "acme/app"
)

var noon = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) time.Time { return noon.Add(-d) }

// table is one key of the record: how it looks in each state, and what each transition
// makes of it.
type table struct {
	states map[string]func() *Delivery
	state  func(d *Delivery) string // the name of the state, without what follows a ":" in states
	rows   []row
}

// row is a transition. to has the state after it for each of the states, or refused.
// rest is for those that to does not name.
type row struct {
	name  string
	setup func(d *Delivery) // more that is in the record before, optional
	do    func(d *Delivery) error
	to    map[string]string
	rest  string
	why   error // of every refusal, optional
	check func(t *testing.T, d *Delivery)
}

// told makes the "nothing is new" of a transition that has no other refusal an error.
func told(changed bool) error {
	if !changed {
		return ErrUnchanged
	}
	return nil
}

func TestTransitions_EveryOneInEveryState(t *testing.T) {
	for key, tab := range map[string]table{
		"entry": entryTable(), "finish": finishTable(), "pull request": pullTable(), "hold": holdTable(),
		"lease": leaseTable(), "ask": askTable(), "rerun": rerunTable(), "commit": commitTable(),
	} {
		for _, r := range tab.rows {
			for s := range r.to {
				require.Contains(t, tab.states, s, "%s, %s", key, r.name)
			}
			for s, build := range tab.states {
				t.Run(key+"/"+r.name+"/"+s, func(t *testing.T) {
					want, ok := r.to[s]
					if !ok {
						want = r.rest
					}
					require.NotEmpty(t, want, "the table does not say what happens")
					before, d := build(), build()
					if r.setup != nil {
						r.setup(before)
						r.setup(d)
					}
					require.Equal(t, before, d, "the state is built the same way twice")
					err := r.do(d)
					if want == refused {
						require.Error(t, err)
						if r.why != nil {
							require.ErrorIs(t, err, r.why)
						}
						assert.Equal(t, before, d, "it changes nothing")
						return
					}
					require.NoError(t, err)
					assert.Equal(t, want, tab.state(d))
					if r.check != nil {
						r.check(t, d)
					}
				})
			}
		}
	}
}

var attemptA, attemptB, lookA, lookB = id(1), id(2), id(3), id(4)

func id(n byte) bson.ObjectID { return bson.ObjectID{11: n} }

func entryOf(outcome string, at time.Time) AutoMerge {
	return AutoMerge{Repo: repo, Number: 7, SHA: "b", Outcome: outcome, At: at}
}

func attempt(n bson.ObjectID, at time.Time) *AutoMerge {
	e := entryOf(AutoMergeMerging, at)
	e.Attempt = n
	return &e
}

func teller(e AutoMerge, look bson.ObjectID) *AutoMerge { //nolint:gocritic // a copy is wanted
	e.Telling = look
	return &e
}

// withEntry is a record with an open pull request 7 at b, and the entry e of that head.
func withEntry(e *AutoMerge) func() *Delivery {
	return func() *Delivery {
		d := &Delivery{TaskKey: "DEMO-1", PRs: []PR{{Repo: repo, Number: 7, State: PROpen, Branch: "hero/DEMO-1", HeadSHA: "b"}}}
		if e != nil {
			c := *e
			c.Under = slices.Clone(e.Under)
			d.AutoMerges = []AutoMerge{c}
		}
		return d
	}
}

func entryState(d *Delivery) string {
	e := d.FindAutoMerge(repo, 7, "b")
	switch {
	case e == nil:
		return "none"
	case e.Outcome == AutoMergeMerged:
		return "merged"
	case e.MergeGoingOn(noon):
		return "merging"
	case e.Outcome == AutoMergeMerging:
		return "unanswered"
	case e.telling(noon):
		return "telling"
	case e.sent() != nil:
		return "verdict over a call"
	}
	return "verdict"
}

func entryTable() table {
	verdict := entryOf(AutoMergeNotMerged, ago(time.Hour))
	over := func(e *AutoMerge, under ...AutoMerge) *AutoMerge { e.Under = under; return e }
	oldTelling := teller(entryOf(AutoMergeWaiting, ago(mergeCall)), lookA)
	waiting, merged := entryOf(AutoMergeWaiting, ago(time.Hour)), entryOf(AutoMergeMerged, ago(time.Hour))
	untold := entryOf(AutoMergeConflict, ago(time.Hour))
	untold.Untold = true
	overCall := entryOf(AutoMergeWaiting, ago(time.Minute))
	busyOthers := func(d *Delivery) {
		for n := range MaxAutoMerges - len(d.AutoMerges) {
			d.AutoMerges = append(d.AutoMerges, AutoMerge{Repo: repo, Number: 100 + n, SHA: "x", Outcome: AutoMergeMerging, Attempt: id(9), At: noon})
		}
	}
	otherHead := func(e AutoMerge) func(*Delivery) { //nolint:gocritic // a copy is wanted
		return func(d *Delivery) { e.SHA = "a"; d.AutoMerges = append(d.AutoMerges, e) }
	}
	otherTold := otherHead(*teller(entryOf(AutoMergeNotMerged, noon), lookA))
	held := func(d *Delivery) {
		d.Unanswered = []UnansweredHold{{Repo: repo, Number: 7, By: lookA, Since: noon}}
	}
	toFinish := func(d *Delivery) { d.Finishes = []MergeFinish{{Repo: repo, Number: 7, SHA: "a"}} }
	start := func(d *Delivery) error { return d.StartMerging(attempt(attemptB, noon)) }
	quiet := func(d *Delivery) error { e := entryOf(AutoMergeWaiting, noon); return d.Settle(&e) }
	drop := func(d *Delivery) error { return d.DropWait(repo, 7, "b", noon) }
	open := func(seen time.Time) func(d *Delivery) error {
		return func(d *Delivery) error { return told(d.NotMergedAt(repo, 7, seen)) }
	}
	takeBack := func(between func(*Delivery)) func(d *Delivery) error {
		return func(d *Delivery) error {
			before, e := d.CopyAutoMerge(repo, 7, "b"), teller(entryOf(AutoMergeConflict, noon), lookB)
			if err := d.Settle(e); err != nil {
				return err
			}
			if between != nil {
				between(d)
			}
			return d.Unsettle(e, before)
		}
	}
	callStays := func(t *testing.T, d *Delivery) {
		if e := d.FindAutoMerge(repo, 7, "b"); e != nil && len(e.Under) > 0 {
			assert.Equal(t, attemptA, d.Sent(repo, 7, "b").Attempt)
		}
	}
	return table{
		state: entryState,
		states: map[string]func() *Delivery{
			"none":                        withEntry(nil),
			"verdict":                     withEntry(&verdict),
			"verdict: it waits":           withEntry(&waiting),
			"verdict: told too long":      withEntry(oldTelling),
			"verdict over a call":         withEntry(over(&overCall, *attempt(attemptA, ago(time.Hour)))),
			"verdict: left untold":        withEntry(&untold),
			"telling":                     withEntry(teller(entryOf(AutoMergeWaiting, ago(mergeCall-time.Millisecond)), lookA)),
			"merging":                     withEntry(over(attempt(attemptA, ago(time.Minute)), verdict)),
			"merging: under an older one": withEntry(over(attempt(id(5), ago(time.Hour)), verdict, *attempt(attemptA, ago(time.Minute)))),
			"unanswered":                  withEntry(over(attempt(attemptA, ago(mergeCall)), verdict)),
			"merged":                      withEntry(&merged),
		},
		rows: []row{
			{name: "start a merge", do: start, rest: "merging", to: map[string]string{"telling": refused, "merged": refused}},
			{name: "start a merge, on hold", do: start, rest: refused, why: ErrOnHold, setup: func(d *Delivery) { d.PRs[0].AddHold(&PRHold{ID: id(8), At: noon}) }},
			{name: "start a merge, nobody knows how one ended", do: start, rest: refused, setup: held},
			{name: "start a merge, one waits to be finished", do: start, rest: refused, setup: toFinish},
			{name: "start a merge, another head is told", do: start, rest: refused, setup: otherTold},
			{name: "start a merge, looks are busy with all others", do: start, rest: "merging", setup: busyOthers,
				to: map[string]string{"none": refused, "telling": refused, "merged": refused}},
			{name: "start the same attempt again", do: func(d *Delivery) error { return d.StartMerging(attempt(attemptA, noon)) }, rest: refused,
				to: map[string]string{"none": "merging", "verdict": "merging", "verdict: it waits": "merging", "verdict: told too long": "merging", "verdict: left untold": "merging"}},
			{name: "take an attempt back", do: func(d *Delivery) error { return d.StopMerging(attempt(attemptA, noon)) }, rest: refused, why: ErrGone,
				to: map[string]string{"merging": "verdict", "merging: under an older one": "unanswered", "unanswered": "verdict", "verdict over a call": "verdict"}},
			{name: "take another attempt back", do: func(d *Delivery) error { return d.StopMerging(attempt(attemptB, noon)) }, rest: refused, why: ErrGone},
			{name: "record a verdict and tell it", do: func(d *Delivery) error { return d.Settle(teller(entryOf(AutoMergeConflict, noon), lookB)) }, rest: "telling", check: callStays,
				to: map[string]string{"telling": refused, "merging": refused, "merging: under an older one": refused, "merged": refused}},
			{name: "record a quiet wait", do: quiet, rest: "verdict", check: callStays, to: map[string]string{"unanswered": "verdict over a call", "verdict over a call": "verdict over a call",
				"telling": refused, "merging": refused, "merging: under an older one": refused, "merged": refused}},
			{name: "record a verdict, nobody knows how a merge ended", do: quiet, rest: refused, setup: held},
			{name: "record a verdict, a merge waits to be finished", do: quiet, rest: refused, why: ErrToFinish, setup: toFinish},
			{name: "record a verdict, another head is merging", do: quiet, rest: refused, setup: otherHead(*attempt(id(6), noon))},
			{name: "record a verdict, the pull request is merged", do: quiet, rest: refused, why: ErrMerged, setup: func(d *Delivery) { d.PRs[0].State = PRMerged }},
			{name: "the task was told", do: func(d *Delivery) error { return d.Told(teller(verdict, lookA)) }, rest: refused, why: ErrGone,
				to: map[string]string{"verdict: told too long": "verdict", "telling": "verdict"}},
			{name: "told by a look that was taken over", do: func(d *Delivery) error { return d.Told(teller(verdict, lookB)) }, rest: refused, why: ErrGone},
			{name: "telling it failed", do: func(d *Delivery) error { return d.NotTold(teller(verdict, lookA)) }, rest: refused, why: ErrGone,
				to: map[string]string{"verdict: told too long": "verdict", "telling": "verdict"}, check: func(t *testing.T, d *Delivery) { assert.True(t, d.FindAutoMerge(repo, 7, "b").LeftUntold(noon)) }},
			{name: "drop an untold verdict", do: func(d *Delivery) error { return d.DropUntold(repo, 7, "b", noon) }, rest: refused,
				to: map[string]string{"verdict: told too long": "none", "verdict: left untold": "none"}},
			{name: "drop an untold verdict, nobody knows how a merge ended", do: func(d *Delivery) error { return d.DropUntold(repo, 7, "b", noon) }, rest: refused, setup: held},
			{name: "the verdict is not told", do: func(d *Delivery) error { return d.Unsettle(teller(verdict, lookA), nil) }, rest: refused, why: ErrGone,
				to: map[string]string{"verdict: told too long": "none", "telling": "none"}},
			{name: "not told by a look that was taken over", do: func(d *Delivery) error { return d.Unsettle(teller(verdict, lookB), &verdict) }, rest: refused, why: ErrGone},
			{name: "record a verdict that is not told", do: takeBack(nil), rest: "verdict", check: callStays, to: map[string]string{"none": "none", "verdict: told too long": "none", "verdict: left untold": "none", "verdict over a call": "verdict over a call",
				"unanswered": "unanswered", "telling": refused, "merging": refused, "merging: under an older one": refused, "merged": refused}},
			{name: "record a verdict that is not told, seen open meanwhile", do: takeBack(func(d *Delivery) { d.NotMergedAt(repo, 7, noon) }), rest: "verdict",
				to: map[string]string{"none": "none", "verdict: told too long": "none", "verdict: left untold": "none", "telling": refused, "merging": refused, "merging: under an older one": refused, "merged": refused}},
			{name: "seen open", do: open(noon), rest: refused, to: map[string]string{
				"merging: under an older one": "merging", "unanswered": "verdict", "verdict over a call": "verdict"}},
			{name: "seen open before the call was over", do: open(ago(time.Hour)), rest: refused},
			{name: "drop a wait", do: drop, rest: refused,
				to: map[string]string{"verdict: it waits": "none", "verdict: told too long": "none", "verdict over a call": "unanswered"}},
			{name: "drop a wait, nobody knows how a merge ended", do: drop, rest: refused, setup: held},
			{name: "drop a wait, a merge waits to be finished", do: drop, rest: refused, setup: toFinish,
				to: map[string]string{"verdict: it waits": "none", "verdict: told too long": "none", "verdict over a call": "unanswered"}},
			{name: "make room", setup: busyOthers, do: func(d *Delivery) error {
				return d.StartMerging(&AutoMerge{Repo: repo, Number: 50, SHA: "x", Outcome: AutoMergeMerging, At: noon})
			}, rest: "none", to: map[string]string{"none": refused, "telling": refused, "merging": refused, "merging: under an older one": refused,
				"unanswered": "unanswered", "verdict over a call": "verdict over a call"}},
		},
	}
}
