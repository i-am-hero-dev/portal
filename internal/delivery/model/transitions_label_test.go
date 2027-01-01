package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func withAsk(a *CIAsk) func() *Delivery {
	return func() *Delivery {
		if a == nil {
			return &Delivery{}
		}
		c := *a
		c.Repo, c.Number = repo, 7
		return &Delivery{CIAsks: []CIAsk{c}}
	}
}

func leaseTable() table {
	take := func(d *Delivery) error { return d.LockCI(repo, 7, lookB, noon, noon.Add(time.Minute)) }
	return table{
		states: map[string]func() *Delivery{
			"free": withAsk(nil), "free: it had one": withAsk(&CIAsk{SHA: "b"}),
			"held": withAsk(&CIAsk{Lease: lookA, LeaseEnds: noon.Add(time.Millisecond)}), "over its time": withAsk(&CIAsk{Lease: lookA, LeaseEnds: noon}),
		},
		state: func(d *Delivery) string {
			switch a := d.ciEntry(repo, 7); {
			case a == nil || a.Lease.IsZero():
				return "free"
			case noon.Before(a.LeaseEnds):
				return "held"
			}
			return "over its time"
		},
		rows: []row{
			{name: "take", do: take, rest: "held", to: map[string]string{"held": refused}, why: ErrLeased,
				check: func(t *testing.T, d *Delivery) { assert.Equal(t, lookB, d.CIAsks[0].Lease) }},
			{name: "give back", do: func(d *Delivery) error { return d.UnlockCI(repo, 7, lookA) }, rest: refused, why: ErrLeaseLost,
				to: map[string]string{"held": "free", "over its time": "free"}},
			{name: "give back the lease of another", do: func(d *Delivery) error { return d.UnlockCI(repo, 7, lookB) }, rest: refused, why: ErrLeaseLost},
		},
	}
}

func askTable() table {
	ask := func(labelled bool) func(*Delivery) error {
		return func(d *Delivery) error { return d.AskCI(repo, 7, "b", labelled, lookA, noon) }
	}
	leased := func(a CIAsk) func() *Delivery { //nolint:gocritic // a copy is wanted
		a.Lease, a.LeaseEnds = lookA, noon.Add(time.Minute)
		return withAsk(&a)
	}
	return table{
		states: map[string]func() *Delivery{
			"none":                     leased(CIAsk{}),
			"none: of an earlier head": leased(CIAsk{SHA: "a", At: noon, Put: true, Again: true}),
			"asked":                    leased(CIAsk{SHA: "b", At: noon}),
			"put":                      leased(CIAsk{SHA: "b", At: ago(CIStartGrace - time.Millisecond), Put: true}),
			"put: 2 minutes ago":       leased(CIAsk{SHA: "b", At: ago(CIStartGrace), Put: true}),
			"put: 10 minutes ago":      leased(CIAsk{SHA: "b", At: ago(CIAskAgain), Put: true}),
			"asked again":              leased(CIAsk{SHA: "b", At: ago(CIAskAgain), Again: true}),
			"put again":                leased(CIAsk{SHA: "b", At: ago(CIAskAgain), Put: true, Again: true}),
		},
		state: func(d *Delivery) string {
			a := d.CIAskOf(repo, 7)
			if a == nil || a.SHA != "b" {
				return "none"
			}
			s := "asked"
			if a.Put {
				s = "put"
			}
			if a.Again {
				s += " again"
			}
			return s
		},
		rows: []row{
			{name: "ask, the label is off", do: ask(false), rest: "asked", to: map[string]string{
				"put": refused, "put: 2 minutes ago": "asked again", "put: 10 minutes ago": "asked again", "asked again": "asked again", "put again": refused}},
			{name: "ask, the label is on", do: ask(true), rest: refused, to: map[string]string{
				"none": "asked", "none: of an earlier head": "asked", "put: 10 minutes ago": "asked again"}},
			{name: "ask without the lease", rest: refused, why: ErrLeaseLost, do: func(d *Delivery) error { return d.AskCI(repo, 7, "b", false, lookB, noon) }},
			{name: "the label is on", rest: refused, why: ErrGone, do: func(d *Delivery) error { return d.LabelPut(repo, 7, "b", lookA, noon) }, to: map[string]string{
				"asked": "put", "put": "put", "put: 2 minutes ago": "put", "put: 10 minutes ago": "put", "asked again": "put again", "put again": "put again"}},
			{name: "first ask", do: func(d *Delivery) error { return d.AskCIFirst(repo, 7, "b", lookA, noon) }, rest: refused, why: ErrUnchanged, to: map[string]string{
				"none": "asked", "none: of an earlier head": "asked"}},
			{name: "the label is on, without the lease", rest: refused, why: ErrLeaseLost, do: func(d *Delivery) error { return d.LabelPut(repo, 7, "b", lookB, noon) }},
		},
	}
}

// A look took longer than its lease, and another one has the label now.
func TestTransitions_AskWithoutTheLease(t *testing.T) {
	d := &Delivery{}
	require.NoError(t, d.LockCI(repo, 7, lookA, noon, noon.Add(time.Minute)))
	require.NoError(t, d.LockCI(repo, 7, lookB, noon.Add(time.Minute), noon.Add(2*time.Minute)))
	require.ErrorIs(t, d.AskCI(repo, 7, "a", false, lookA, noon.Add(time.Minute)), ErrLeaseLost)
	assert.Nil(t, d.CIAskOf(repo, 7))

	require.NoError(t, d.AskCI(repo, 7, "b", false, lookB, noon.Add(time.Minute)))
	require.ErrorIs(t, d.LabelPut(repo, 7, "b", lookA, noon.Add(time.Minute)), ErrLeaseLost)
	assert.False(t, d.CIAskOf(repo, 7).Put)
	require.NoError(t, d.UnlockCI(repo, 7, lookB))
	require.ErrorIs(t, (&Delivery{}).AskCI(repo, 7, "b", false, lookA, noon), ErrLeaseLost, "nobody took it")
	require.ErrorIs(t, d.LabelPut(repo, 7, "b", id(0), noon), ErrLeaseLost, "no id is no lease")
}

func rerunTable() table {
	of := func(try byte, at time.Time, asked, again bool) *Rerun {
		return &Rerun{Repo: repo, Number: 7, SHA: "b", Check: "tests", Job: 1, Try: id(try), At: at, Asked: asked, Again: again}
	}
	with := func(r *Rerun) func() *Delivery {
		return func() *Delivery {
			if r == nil {
				return &Delivery{}
			}
			return &Delivery{Reruns: []Rerun{*r}}
		}
	}
	start := func(seen *Rerun) func(d *Delivery) error {
		// The flags of the try say the opposite of the truth: the model sets them itself.
		return func(d *Delivery) error { return d.StartRerun(of(2, noon, true, seen == nil), seen) }
	}
	seen := of(1, ago(CIStartGrace), false, false)
	return table{
		states: map[string]func() *Delivery{
			"none": with(nil), "tried": with(of(1, ago(CIStartGrace-time.Millisecond), false, false)), "tried: 2 minutes ago": with(seen),
			"asked": with(of(1, noon, true, false)), "asked: 2 minutes ago": with(of(1, ago(CIStartGrace), true, false)),
			"tried again": with(of(1, ago(CIStartGrace), false, true)), "asked again": with(of(1, ago(CIStartGrace), true, true)),
		},
		state: func(d *Delivery) string {
			r := d.RerunOf(&Rerun{Repo: repo, Number: 7, SHA: "b", Check: "tests"})
			if r == nil {
				return "none"
			}
			s := "tried"
			if r.Asked {
				s = "asked"
			}
			if r.Again {
				s += " again"
			}
			return s
		},
		rows: []row{
			{name: "first try", do: start(nil), rest: refused, why: ErrOvertaken, to: map[string]string{"none": "tried"}},
			{name: "try once more", do: start(seen), rest: refused, to: map[string]string{"tried: 2 minutes ago": "tried again", "asked: 2 minutes ago": "tried again"}},
			{name: "try once more, another look did", do: start(of(3, ago(time.Hour), false, false)), rest: refused, why: ErrOvertaken},
			{name: "take the first try back", do: func(d *Delivery) error { return d.DropRerun(seen, nil) }, rest: "none", to: map[string]string{"none": refused}},
			{name: "take the second try back", do: func(d *Delivery) error { return d.DropRerun(seen, of(3, ago(time.Hour), true, false)) }, rest: "asked", to: map[string]string{"none": refused}},
			{name: "take back the try of another look", do: func(d *Delivery) error { return d.DropRerun(of(2, noon, false, false), nil) }, rest: refused, why: ErrGone},
			{name: "GitHub took it", do: func(d *Delivery) error { return d.RerunAsked(seen) }, rest: "asked", to: map[string]string{
				"none": refused, "tried again": "asked again", "asked again": "asked again"}},
			{name: "GitHub took the try of another look", do: func(d *Delivery) error { return d.RerunAsked(of(2, noon, false, false)) }, rest: refused, why: ErrGone},
		},
	}
}

// A second run is asked for twice at most, whatever the caller says about the try.
func TestTransitions_NoThirdRerun(t *testing.T) {
	try := func(n byte, at time.Time) *Rerun {
		return &Rerun{Repo: repo, Number: 7, SHA: "b", Check: "tests", Job: 1, Try: id(n), At: at, Again: n == 1, Asked: true}
	}
	d := &Delivery{}
	require.NoError(t, d.StartRerun(try(1, noon), nil))
	first := d.RerunOf(try(1, noon))
	assert.False(t, first.Again, "a first try is no second one")
	assert.False(t, first.Asked, "GitHub has not answered it yet")

	seen := *first
	later := noon.Add(CIStartGrace)
	require.NoError(t, d.StartRerun(try(2, later), &seen))
	second := *d.RerunOf(try(2, later))
	assert.True(t, second.Again, "the try after a stored one is the second")

	require.ErrorIs(t, d.StartRerun(try(3, later.Add(CIStartGrace)), &second), ErrNoRun, "no third")
}

// The first ask before a new run by the label writes once per head; one that was asked
// for already is no write, also for a look that lost the lease.
func TestTransitions_FirstAskOnce(t *testing.T) {
	d := &Delivery{}
	require.NoError(t, d.LockCI(repo, 7, lookA, noon, noon.Add(time.Minute)))
	require.NoError(t, d.AskCIFirst(repo, 7, "b", lookA, noon))
	require.NoError(t, d.LabelPut(repo, 7, "b", lookA, noon))
	before := *d.CIAskOf(repo, 7)

	require.ErrorIs(t, d.AskCIFirst(repo, 7, "b", lookA, noon.Add(time.Hour)), ErrUnchanged)
	require.ErrorIs(t, d.AskCIFirst(repo, 7, "b", lookB, noon.Add(time.Hour)), ErrUnchanged)
	assert.Equal(t, before, *d.CIAskOf(repo, 7), "neither moved the time nor took Put or Again")

	require.ErrorIs(t, d.AskCIFirst(repo, 7, "c", lookB, noon.Add(time.Hour)), ErrLeaseLost, "a new head needs the lease")
	require.NoError(t, d.AskCIFirst(repo, 7, "c", lookA, noon.Add(time.Hour)))
	assert.Equal(t, "c", d.CIAskOf(repo, 7).SHA)
}
