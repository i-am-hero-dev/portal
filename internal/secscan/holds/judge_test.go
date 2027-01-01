package holds_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/internal/secscan/model"
)

func sweep(t *testing.T, r *rig, f model.Finding) int {
	t.Helper()
	r.queued(nil, []model.Finding{f})
	failed, err := r.Sweep(context.Background())
	require.NoError(t, err)
	return failed
}

// A commit on the line after production is decided first and held after.
func TestSweep_ACommitOnTheLineIsHeld(t *testing.T) {
	r, f := newRig(t), finding()
	r.lines.EXPECT().Get(mock.Anything, f.ProjectID).Return(line(sha), nil).Once()
	r.decides(f, model.HoldPending, model.HoldHolding, true)
	in := r.holdsOnce(f, nil)
	r.decides(f, model.HoldHolding, model.Held, true)

	assert.Zero(t, sweep(t, r, f))
	assert.Equal(t, f.ID.Hex(), in.Key)
	assert.Equal(t, sha, in.SHA)
	assert.Equal(t, "the security scan found a line that looks like a secret in commit bbbbbbbb: see DEMO-7", in.Reason)
	assert.NotContains(t, in.Reason, f.Path)
}

// What the line and GitHub say, and how long the finding has waited, decide its state.
func TestSweep_HowAPendingFindingIsJudged(t *testing.T) {
	week := 7 * 24 * time.Hour
	lagging := line(sha)
	lagging.Base = "older"
	noProduction, otherRepo := line(sha), line(sha)
	noProduction.Production, otherRepo.Repo = "", "acme/site"
	type gh struct {
		total int
		known bool
		err   error
	}
	for name, c := range map[string]struct {
		line    *releasemodel.Line
		lineErr error
		github  *gh
		age     time.Duration
		to      string // "" = stays pending
		failed  int    // only what the next sweep should not meet
	}{
		"no release line":                {lineErr: release.ErrNotFound, to: model.HoldUnknown},
		"no production":                  {line: noProduction, to: model.HoldUnknown},
		"the line of another repo":       {line: otherRepo, to: model.HoldUnknown},
		"the database fails":             {lineErr: errors.New("away"), age: 2 * week, failed: 1},
		"live":                           {line: line(), github: &gh{known: true}, to: model.HoldLive},
		"neither has it yet":             {line: line(), github: &gh{total: 1, known: true}},
		"more than the limit":            {line: line(), github: &gh{total: 900, known: true}},
		"GitHub does not know it":        {line: line(), github: &gh{}},
		"GitHub answers with an error":   {line: line(), github: &gh{known: true, err: errors.New("403 rate limit")}},
		"a line that is read again":      {line: lagging, github: &gh{known: true}, to: model.HoldLive},
		"exactly seven days":             {line: line(), github: &gh{}, age: week},
		"older than seven days":          {line: line(), github: &gh{}, age: week + time.Millisecond, to: model.HoldUnknown},
		"old, a line that is read again": {line: lagging, github: &gh{total: 3, known: true}, age: 2 * week, to: model.HoldUnknown},
		"old, live":                      {line: line(), github: &gh{known: true}, age: 2 * week, to: model.HoldLive},
		"a prefix on the line is none":   {line: line(sha[:39] + "c"), github: &gh{total: 1, known: true}},
	} {
		t.Run(name, func(t *testing.T) {
			r, f := newRig(t), finding()
			if c.age > 0 {
				f.FoundAt = now.Add(-c.age)
			}
			r.lines.EXPECT().Get(mock.Anything, f.ProjectID).Return(c.line, c.lineErr).Once()
			if c.github != nil {
				r.between(f, c.github.total, c.github.known, c.github.err)
			}
			if c.to == "" {
				r.looked(f, model.HoldPending)
			} else {
				r.decides(f, model.HoldPending, c.to, true)
			}
			assert.Equal(t, c.failed, sweep(t, r, f))
			for _, e := range r.logs.All() {
				assert.NotContains(t, e.ContextMap(), "error", "only the kind of a failure is logged")
			}
		})
	}
}

// A finding without a tenant is not worked off and does not stop the next one.
func TestSweep_AFindingWithoutATenant(t *testing.T) {
	r, nobody, next := newRig(t), finding(), finding()
	nobody.TenantID, next.TaskKey = "", ""
	r.queued([]model.Finding{nobody}, []model.Finding{nobody, next})
	r.decides(next, model.HoldPending, model.HoldUnknown, true)
	failed, err := r.Sweep(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 2, failed)
}

// A finding of a project that is gone has no task and waits for none.
func TestSweep_AProjectThatIsGone(t *testing.T) {
	r, f := newRig(t), finding()
	f.TaskKey = ""
	r.decides(f, model.HoldPending, model.HoldUnknown, true)
	assert.Zero(t, sweep(t, r, f))
}

// Somebody else decided first: nothing more is written and no hold is asked for.
func TestSweep_TheLoserDropsWhatItFound(t *testing.T) {
	r, f := newRig(t), finding()
	r.lines.EXPECT().Get(mock.Anything, f.ProjectID).Return(line(sha), nil).Once()
	r.decides(f, model.HoldPending, model.HoldHolding, false)
	assert.Zero(t, sweep(t, r, f))
}

// Another worker found the commit live or gave up: this one writes nothing more.
func TestSweep_TheLoserOfAFinalStateWritesNothing(t *testing.T) {
	r, f := newRig(t), finding()
	r.lines.EXPECT().Get(mock.Anything, f.ProjectID).Return(line(), nil).Once()
	r.between(f, 0, true, nil)
	r.decides(f, model.HoldPending, model.HoldLive, false)
	assert.Zero(t, sweep(t, r, f))
}

// A decision that cannot be stored goes to the back of its queue.
func TestSweep_AFailedWriteGoesToTheBack(t *testing.T) {
	r, f := newRig(t), finding()
	r.lines.EXPECT().Get(mock.Anything, f.ProjectID).Return(line(sha), nil).Once()
	r.store.EXPECT().DecideHold(mock.Anything, f.ID, model.HoldPending, model.HoldHolding, mock.Anything).Return(false, errors.New("away")).Once()
	r.looked(f, model.HoldPending)
	assert.Equal(t, 1, sweep(t, r, f))
}

// A call of GitHub that hangs ends at its limit, and the look is still noted.
func TestSweep_AHangingCallDoesNotStopTheNextOne(t *testing.T) {
	r, hangs, next := newRig(t), finding(), finding()
	next.TaskKey = "" // judged without the line: its project is gone
	r.queued(nil, []model.Finding{hangs, next})
	r.lines.EXPECT().Get(mock.Anything, hangs.ProjectID).Return(line(), nil).Once()
	r.github.EXPECT().OpenScan(mock.Anything, "alice", hangs.ProjectID, "acme/shop").Return(r.repo, nil).Once()
	r.repo.EXPECT().Between(mock.Anything, prod, sha, 1).RunAndReturn(func(ctx context.Context, _, _ string, _ int) ([]string, int, bool, error) {
		<-ctx.Done()
		return nil, 0, false, ctx.Err()
	}).Once()
	r.looked(hangs, model.HoldPending)
	r.decides(next, model.HoldPending, model.HoldUnknown, true)
	_, err := r.Sweep(context.Background())
	require.NoError(t, err)
}
