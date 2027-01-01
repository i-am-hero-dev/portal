package temporal

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	walmodel "iamhero.dev/internal/wal/model"
)

var finished = mock.AnythingOfType("*model.Result")

// step of the clock of finer: less and more than a millisecond.
const tick = time.Second + 345_678*time.Nanosecond

// finer has the clock move by a tick at each look, and returns what it said.
func (r *rig) finer() *[]time.Time {
	said := []time.Time{}
	r.scans.Now = func() time.Time {
		r.now = r.now.Add(tick)
		said = append(said, r.now)
		return r.now
	}
	return &said
}

// endedFirst asserts that the first try of Finish got the first finish tick as its end.
func (r *rig) endedFirst(said []time.Time) {
	r.t.Helper()
	assert.Equal(r.t, said[1].Truncate(time.Millisecond), r.offered()[0].EndedAt.Truncate(time.Millisecond))
}

// kept is the result that the first try of Finish stored, as the store gives it back.
func (r *rig) kept() *model.Result {
	ms := func(n int) time.Time { return r.now.Add(time.Duration(n) * tick).Truncate(time.Millisecond) }
	return &model.Result{StartedAt: ms(1), EndedAt: ms(2), Repos: 2}
}

// offered are the results that were offered to the store, in order.
func (r *rig) offered() []*model.Result {
	r.t.Helper()
	var out []*model.Result
	for _, args := range calls(r.store.Calls, "Finish") {
		res, ok := args.Get(2).(*model.Result)
		require.True(r.t, ok)
		out = append(out, res)
	}
	return out
}

func TestReport_TheAnswerOfTheResultWasLost(t *testing.T) {
	r := newRig(t)
	said := r.finer()
	r.step(r.on("a", "x"))
	kept := r.kept()
	kept.Commits = 7 // only what is stored says so
	r.store.EXPECT().Finish(alice, r.id, finished).Return(nil, false, errAnswerLost).Once()
	r.store.EXPECT().Finish(alice, r.id, finished).Return(kept, false, nil).Once()
	r.logs(1)
	r.inserts(1)
	r.scan()
	require.Len(t, *said, 3, "one to begin, and two tries to finish")
	require.Len(t, r.offered(), 2)
	r.endedFirst(*said)
	require.Len(t, r.entries(), 1)
	assert.Contains(t, r.entries()[0].Body, "- commits read: 7\n", "of the first try")
	assert.Zero(t, r.told, "nobody knew then that it was stored")
}

// Whatever happened to the record meanwhile, the second try reports what the store says
// the first one stored: TestMongo_ARepeatedResultKeepsWhatHappenedSince.
func TestReport_TheEntryFailedAtFirst(t *testing.T) {
	for name, passed := range map[string]bool{"as it was": false, "problem passed": true} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.push(shop, "b", "x")
			r.git.commit(shop, "b", nil, secscan.ErrUnreadable, nil)
			r.lists(shop, "a", "b", "b")
			r.stands(shop, "b", true, nil)
			said := r.finer()
			r.step(r.on("a", "x"))
			kept := r.kept()
			kept.Problems = []model.Problem{{Repo: shop, Why: "GitHub does not give commit bbbbbbbb", From: sha("a"), Head: sha("b"), Passed: passed}}
			r.store.EXPECT().Finish(alice, r.id, finished).RunAndReturn(accept).Once()
			r.store.EXPECT().Finish(alice, r.id, finished).Return(kept, false, nil).Once()
			r.logs(2)
			r.log.storage.EXPECT().Insert(alice, mock.Anything).Return(false, errNotDone).Once()
			r.inserts(1)
			r.scan()
			assert.Equal(t, 2, r.log.calls)
			assert.Equal(t, 1, r.told)
			require.Len(t, *said, 3)
			require.Len(t, r.offered(), 2)
			r.endedFirst(*said)
			require.Len(t, r.offered()[0].Problems, 1)
			all := r.entries()
			require.Len(t, all, 2)
			assert.Contains(t, all[1].Body, "- repos: 2, not read in full: 1\n- commits read: 0\n")
			assert.Equal(t, all[0].ImportKey, all[1].ImportKey)
		})
	}
}

// The store adds an entry with this key once: TestAppend_AKeyWhoseWriteFailedOrLostItsAnswer.
func TestReport_TheAnswerOfTheEntryWasLost(t *testing.T) {
	r := newRig(t)
	r.step(r.on("a", "x"))
	r.store.EXPECT().Finish(alice, r.id, finished).RunAndReturn(accept).Once()
	r.store.EXPECT().Finish(alice, r.id, finished).Return(&model.Result{StartedAt: r.now, Repos: 2}, false, nil).Once()
	r.logs(2)
	r.log.storage.EXPECT().Insert(alice, mock.Anything).Return(false, errAnswerLost).Once()
	r.log.storage.EXPECT().Insert(alice, mock.Anything).Return(false, nil).Once()
	r.log.storage.EXPECT().ByKey(alice, "DEMO", mock.Anything).Return(&walmodel.Entry{}, nil).Once()
	r.scan()
	assert.Equal(t, 2, r.log.calls)
	all := r.entries()
	require.Len(t, all, 2)
	assert.Equal(t, all[0].ImportKey, all[1].ImportKey)
	assert.Equal(t, 1, r.told)
	assert.Zero(t, r.log.told, "the page catches up on its next refresh")
}

// The whole step ran and its answer was lost. The second run says other numbers.
func TestReport_TheStepRanTwice(t *testing.T) {
	r := newRig(t)
	r.finer()
	r.scans.CanAsk = true
	r.step(nil)
	a := &Activities{Scanner: r.scans, Reader: r.reader()}
	res := func(found int) model.Result {
		return model.Result{StartedAt: r.now, Repos: 2, Found: found, Read: &model.ReadResult{Problems: []model.Problem{{Repo: shop, Why: "by a model"}}}}
	}
	first, second, stored := res(3), res(9), res(3)
	r.reads.EXPECT().Spent(alice, r.id, r.now).Return(0, false, nil).Twice()
	r.store.EXPECT().Finish(alice, r.id, finished).RunAndReturn(accept).Once()
	r.store.EXPECT().Finish(alice, r.id, finished).Return(&stored, false, nil).Once()
	r.logs(2)
	r.inserts(1)
	r.log.storage.EXPECT().Insert(alice, mock.Anything).Return(false, nil).Once()
	r.log.storage.EXPECT().ByKey(alice, "DEMO", mock.Anything).Return(&walmodel.Entry{}, nil).Once()
	require.NoError(t, a.Finish(r.ctx, r.input(), first))
	require.NoError(t, a.Finish(r.ctx, r.input(), second))
	all := r.entries()
	require.Len(t, all, 2)
	assert.Equal(t, all[0].ImportKey, all[1].ImportKey)
	assert.Equal(t, all[0].Body, all[1].Body, "of what is stored, not of the repeat")
	assert.Equal(t, "Security scan: complete, findings: 3", all[1].Title, "what no model read is not counted here")
	assert.Equal(t, 1, r.told)
	assert.Equal(t, 1, r.log.told)
}

func TestReport_TurnedOffBeforeTheEnd(t *testing.T) {
	for name, on := range map[string]bool{"left off": false, "on again": true} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.push(shop, "b", starts)
			off := r.on("a", "x")
			off.Offs, off.Version = 1, 2
			if !on {
				off.EveryDays = 0
			}
			r.step(r.on("a", "x"))
			r.git.commit(shop, "b", r.git.commits[sha("b")], nil, func() { r.holds(off) })
			r.lists(shop, "a", "b", "b")
			r.takesFindings()
			r.store.EXPECT().Move(alice, r.id, 0, shop, sha("a"), sha("b")).Return(secscan.ErrMoved).Once()
			r.refuses() // and no report
			assert.Zero(t, r.scan().Offs, "the store refuses one of before it was off")
			assert.Zero(t, r.log.calls)
			assert.Zero(t, r.told)
		})
	}
}

func TestReport_ALateStep(t *testing.T) {
	r := newRig(t)
	r.step(nil)
	a := &Activities{Scanner: r.scans}
	r.store.EXPECT().Finish(alice, r.id, finished).RunAndReturn(accept).Once()
	r.store.EXPECT().Finish(alice, r.id, finished).Return(nil, false, nil).Once()
	r.logs(1)
	r.inserts(1)
	require.NoError(t, a.Finish(r.ctx, r.input(), model.Result{StartedAt: r.now, Commits: 2}))
	require.NoError(t, a.Finish(r.ctx, r.input(), model.Result{StartedAt: r.now.Add(-time.Millisecond), Commits: 1}), "not tried again")
	require.Len(t, r.entries(), 1)
	assert.Contains(t, r.entries()[0].Body, "- commits read: 2\n")
	assert.Equal(t, 1, r.told)
}
