package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// "What changes along with it" of docs/delivery-states.md, by an event and by a settled
// read, which adds one look of its own to each.
func TestTransitions_WhatChangesAlongWithThePullRequest(t *testing.T) {
	const kept, gone = true, false
	type after struct {
		headChanges, looks int
		checks             bool
		old                []string
	}
	for name, tc := range map[string]struct {
		from, state, base, before, head string
		event, read                     after
	}{
		"another head":               {PROpen, PROpen, "", "b", "c", after{2, 0, gone, []string{"a", "b"}}, after{2, 1, gone, []string{"a", "b"}}},
		"a head that was one before": {PROpen, PROpen, "", "b", "a", after{2, 1, gone, []string{"a", "b"}}, after{2, 2, gone, []string{"a", "b"}}},
		"another base":               {PROpen, PROpen, "next", "", "b", after{1, 1, kept, []string{"a"}}, after{1, 1, kept, []string{"a"}}},
		"not open any more":          {PROpen, PRClosed, "", "", "b", after{1, 1, gone, []string{"a"}}, after{1, 1, kept, []string{"a"}}},
		"open again":                 {PRClosed, PROpen, "", "", "b", after{1, 1, kept, []string{"a"}}, after{2, 1, kept, []string{"a"}}},
	} {
		build := func() (*Delivery, *PR) {
			d := withPull(pullOf(tc.from, ""))()
			d.PRs[0].Checks = []PRCheck{{Name: "tests", Conclusion: "success", At: ago(time.Hour)}}
			return d, &d.PRs[0]
		}
		check := func(t *testing.T, want after, p *PR) {
			t.Helper()
			assert.Equal(t, want, after{p.HeadChanges, p.Looks, len(p.Checks) == 1, p.OldHeads})
			assert.Equal(t, Live{SHA: tc.head, State: tc.state, Base: tc.base}, p.Live())
		}
		t.Run(name+"/event", func(t *testing.T) {
			d, _ := build()
			require.True(t, d.FollowPR(&PR{Repo: repo, Number: 7, State: tc.state, Base: tc.base, Branch: "hero/DEMO-1", HeadSHA: tc.head, At: noon},
				&HeadEvent{Repo: repo, Before: tc.before, Head: tc.head, At: noon}))
			check(t, tc.event, d.FindPR(repo, 7))
		})
		t.Run(name+"/read", func(t *testing.T) {
			d, p := build()
			require.NoError(t, d.Confirm(p, p.ReadAs(Live{SHA: tc.head, State: tc.state, Base: tc.base}, true), noon))
			check(t, tc.read, p)
		})
	}
}

// One entry for each environment.
func TestTransitions_Deploys(t *testing.T) {
	of := func(env, sha string, at time.Time) Deploy { return Deploy{Env: env, SHA: sha, At: at, MarkedAt: at} }
	again := of(EnvProduction, "a", ago(time.Hour))
	again.MarkedAt = noon
	d := &Delivery{}
	assert.True(t, d.SetDeploy(of("staging", "a", ago(time.Hour)), nil))
	assert.True(t, d.SetDeploy(of(EnvProduction, "a", ago(time.Hour)), nil))
	assert.False(t, d.SetDeploy(of(EnvProduction, "a", noon), nil))
	assert.Equal(t, []Deploy{of("staging", "a", ago(time.Hour)), again}, d.Deploys, "the same one keeps its time")
	assert.True(t, d.SetDeploy(of(EnvProduction, "b", noon), nil))
	assert.Equal(t, []Deploy{of("staging", "a", ago(time.Hour)), of(EnvProduction, "b", noon)}, d.Deploys)
	assert.True(t, d.DropDeploy(EnvProduction, nil, noon))
	assert.Equal(t, []Deploy{of("staging", "a", ago(time.Hour))}, d.Deploys)
	assert.False(t, d.DropDeploy(EnvProduction, nil, noon))
}
