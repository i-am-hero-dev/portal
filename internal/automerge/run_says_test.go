package automerge

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/prci/runsays"
	taskmodel "iamhero.dev/internal/task/model"
)

// saidRuns is what the check runs say of themselves, by their id.
type saidRuns struct {
	says    map[int64]runsays.Said
	saysErr error
	saying  func() // runs before the answer, once
}

func (r *saidRuns) Says(_ context.Context, run int64) (runsays.Said, error) {
	runHook(&r.saying)
	return r.says[run], r.saysErr
}

const sentBack = "PR #7 not merged: ci red: check build failure. The task is back in progress: fix the check on the PR branch"

func TestFail_TheRunSaysWhatFailed(t *testing.T) {
	for name, tc := range map[string]struct {
		says   runsays.Said
		err    error
		change func(c *Check)
		want   string
	}{
		"a server did not start": {
			says: runsays.Said{Failed: "TestExport in acme.example/shop", Missing: []string{"MongoDB"}},
			want: ". Failed first: `TestExport in acme.example/shop`. The shared MongoDB of that run did not start, which is a fault of the CI machine: look there first",
		},
		"neither did, and more failed": {
			says: runsays.Said{Failed: "TestA", Others: []string{"TestB", "TestC"}, More: 4, Missing: []string{"MongoDB", "Redis"}},
			want: ". Failed first: `TestA`. Failed too: `TestB`, `TestC` and 4 more. The shared MongoDB and Redis of that run did not start, which is a fault of the CI machine: look there first",
		},
		"the servers were there":    {says: runsays.Said{Failed: "TestA"}, want: ". Failed first: `TestA`"},
		"a name that ends the code": {says: runsays.Said{Failed: "Test`[x](https://example.com)"}, want: ". Failed first: `Test'[x](https://example.com)`"},
		"an older run":              {},
		"it cannot be read":         {says: runsays.Said{Failed: "TestA"}, err: errors.New("502")},
		"an app nobody trusts":      {says: runsays.Said{Failed: "TestA"}, change: func(c *Check) { c.AppID = 1 }},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, taskmodel.StatusReview)
			w.reserves("+a", "-a")
			red := w.job(5, "build", "failure", failedLog)
			if tc.change != nil {
				tc.change(&red)
			}
			w.gh.repo.checks, w.gh.repo.saidRuns = []Check{red}, saidRuns{says: map[int64]runsays.Said{5: tc.says}, saysErr: tc.err}
			for range 2 {
				assert.Equal(t, ActionFail, w.run(t).Action)
			}
			assert.Equal(t, []string{sentBack + tc.want + "."}, w.tasks.comments)
			assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves)
			assert.Empty(t, w.gh.repo.merges)
		})
	}
}

// The task was moved and the comment failed. The next look tells it, also when it finds
// something else by then or GitHub does not answer: the advice is stored with the verdict.
func TestFail_WhatTheRunSaysAfterALostComment(t *testing.T) {
	for name, state := range map[string]string{"the same verdict": "clean", "a conflict since": "dirty"} {
		w := newWorld(t, taskmodel.StatusReview)
		w.reserves("+a", "ra", "+a")
		w.gh.repo.checks = []Check{w.job(5, "build", "failure", failedLog)}
		w.gh.repo.says = map[int64]runsays.Said{5: {Failed: "TestA", Missing: []string{"MongoDB"}}}
		w.tasks.failNext = 1
		_, err := w.act.Run(context.Background(), w.in)
		require.Error(t, err, name)
		w.gh.repo.pr.MergeableState, w.gh.repo.says, w.gh.repo.saysErr = state, nil, errors.New("502")
		w.run(t)
		require.NotEmpty(t, w.tasks.comments, name)
		assert.Contains(t, w.tasks.comments[0], sentBack+". Failed first: `TestA`. The shared MongoDB of that run", name)
		assert.Len(t, w.tasks.moves, 1, name)
	}
}

// Two runs of a check are red, and the later one was only cut off: the one with the fault is
// told, in whatever order GitHub lists them.
func TestFail_TheRunThatIsJudged(t *testing.T) {
	for _, turned := range []bool{false, true} {
		w := newWorld(t, taskmodel.StatusReview)
		w.gh.repo.checks = []Check{w.job(5, "build", "failure", failedLog), w.job(6, "build", "failure", limitLog)}
		if turned {
			slices.Reverse(w.gh.repo.checks)
		}
		w.gh.repo.says = map[int64]runsays.Said{5: {Failed: "TestFault"}, 6: {Failed: "TestOther"}}
		w.run(t)
		assert.Equal(t, []string{sentBack + ". Failed first: `TestFault`."}, w.tasks.comments)
	}
}

// A push while GitHub is asked what the run says: the task stays.
func TestFail_APushWhileTheRunIsRead(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.gh.repo.checks = []Check{w.job(5, "build", "failure", failedLog)}
	w.gh.repo.saying = func() { w.gh.repo.pr.HeadSHA = sha2 }
	assert.Equal(t, Result{Action: ActionWait, Reason: movedWait}, w.run(t))
	assert.Empty(t, w.tasks.moves)
	assert.Empty(t, w.tasks.comments)
}
