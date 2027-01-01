package refresh_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
)

// twoReviewed is main with a and b of DEMO-1, read, with b reviewed.
func twoReviewed(t *testing.T) (records, *mainBranch) {
	r, gh := released(ok("DEMO-1", "b"))
	gh.add("a", "feat: one (DEMO-1)")
	gh.add("b", "feat: more (DEMO-1)")
	got, _ := reread(t, &r, gh)
	require.Equal(t, "b", got)
	return r, gh
}

func rollback(id string) *release.Rollback {
	return &release.Rollback{Repo: "Acme/App", SHA: sha("0"), Off: []string{sha("b"), sha("a")}, ID: id}
}

// marker is a site that gets the marker of a rollback to "0": production is written.
func marker(t *testing.T, r records) *site {
	s := newSite(t, r)
	s.releasedBy(project)
	s.lines.EXPECT().SetProduction(mock.Anything, project, "acme/app", sha("0"), mock.Anything).Return(nil).Once()
	return s
}

// hold is the mark that a rollback adds for a.
func hold(id string) func(*model.Mark) bool {
	return func(m *model.Mark) bool {
		return m.Kind == model.KindHold && m.SHA == sha("a") && m.RollbackID == id && m.ByType == actor.TypeSystem
	}
}

// sends delivers the marker whose hold is new, and returns that hold.
func sends(t *testing.T, r records, id string) model.Mark {
	t.Helper()
	s := marker(t, r)
	var added model.Mark
	s.marks.EXPECT().Add(mock.Anything, mock.MatchedBy(hold(id))).Run(func(_ context.Context, m *model.Mark) {
		m.ID = bson.NewObjectID()
		added = *m
	}).Return(nil).Once()
	n, held, err := s.svc.RolledBack(agent("deploy"), rollback(id))
	require.NoError(t, err)
	assert.Equal(t, []int{1, 1}, []int{n, held})
	return added
}

// again delivers a marker whose hold the database has already.
func again(t *testing.T, r records, id string, wantHeld int) {
	t.Helper()
	s := marker(t, r)
	s.marks.EXPECT().Add(mock.Anything, mock.MatchedBy(hold(id))).Return(release.ErrRollbackKnown).Once()
	n, held, err := s.svc.RolledBack(agent("deploy"), rollback(id))
	require.NoError(t, err)
	assert.Equal(t, []int{1, wantHeld}, []int{n, held})
}

// Production goes from b back to 0. The commits after it have to ship again and
// all have an ok: only the hold keeps the release that failed from being the
// candidate at once.
func TestRolledBack_HoldsWhatFailed(t *testing.T) {
	r, _ := twoReviewed(t)
	s := newSite(t, r)
	s.deploys("acme/app", "b")

	r.running = "acme/app@" + sha("b")
	_, _, err := newSite(t, r).svc.RolledBack(agent("deploy"), &release.Rollback{Repo: "acme/app", SHA: sha("0"), Off: []string{sha("a")}})
	require.ErrorIs(t, err, release.ErrNotRunning, "a late marker") // and nothing is written

	r.running = "acme/app@" + sha("0")
	mark := sends(t, r, "one")
	r.marks = []model.Mark{mark}
	again(t, r, "one", 1)
	a := offers(t, r, "")
	assert.Equal(t, release.ReasonHold, a.Blocked.Reason)
	assert.Equal(t, sha("a"), a.Blocked.Commit.SHA, "the first commit after production, so all wait")
	assert.Contains(t, a.Blocked.Detail, "rolled back from bbbbbbbb to 00000000")

	s = newSite(t, r)
	s.has(mark)
	_, err = s.svc.ClearOfAgent(agent("deploy"), project, mark.ID.Hex())
	require.ErrorIs(t, err, release.ErrPersonsMark, "an orchestrator run does not end it")
	clears(t, r, alice(), mark, "", false) // nobody is named: a user
	r.marks = nil
	again(t, r, "one", 0) // its marker once more does not bring the hold back
	offers(t, r, "b")

	// b ships again and fails again, and no marker told of it: production is "0"
	// all the time, but this is another rollback.
	r.marks = []model.Mark{sends(t, r, "two")}
	offers(t, r, "")

	for _, in := range []release.Rollback{{}, {Off: []string{"abc"}}, {Off: []string{sha("0")}}, {Off: []string{sha("a")}, ID: "a b"}} {
		in.Repo, in.SHA = "acme/app", sha("0")
		_, _, err = newSite(t, r).svc.RolledBack(alice(), &in)
		require.Error(t, err)
	}
}

// The deploy that failed told nobody, so production is the older commit already
// when the first marker of the rollback comes. It holds all the same, also when
// it does not say which rollback it is.
func TestRolledBack_AfterALostDeployMarker(t *testing.T) {
	for _, id := range []string{"one", ""} {
		r, _ := twoReviewed(t)
		mark := sends(t, r, id)
		r.marks = []model.Mark{mark}
		if id != "" { // and sent again: one hold
			again(t, r, id, 1)
		} else { // the open hold of the system is this one: nothing is added
			s := marker(t, r)
			_, held, err := s.svc.RolledBack(alice(), rollback(id))
			require.NoError(t, err)
			assert.Equal(t, 1, held)
		}
		a := offers(t, r, "")
		assert.Equal(t, release.ReasonHold, a.Blocked.Reason)
		assert.Len(t, newSite(t, r).state().Marks, 1)
	}
}

// atOnce delivers the marker of one rollback eight times at the same moment.
func atOnce(t *testing.T, s *site, id string) (held []int) {
	t.Helper()
	const n = 8
	held = make([]int, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { _, held[i], errs[i] = s.svc.RolledBack(alice(), rollback(id)) })
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	return held
}

// The marker of one rollback arrives many times at once (a retry after a timeout): the
// database lets one hold through, and every delivery says what is true of the commit.
func TestRolledBack_DeliveredAtOnce(t *testing.T) {
	r, _ := twoReviewed(t)
	delivered := func(r records, first error, times int) *site {
		s := newSite(t, r)
		s.cfg.Refresh = nil // the capture of the starts is not made for goroutines
		s.build("")
		s.releasedBy(project)
		s.lines.EXPECT().SetProduction(mock.Anything, project, "acme/app", sha("0"), mock.Anything).Return(nil).Times(8)
		if first == nil {
			s.marks.EXPECT().Add(mock.Anything, mock.Anything).Return(nil).Once()
		}
		s.marks.EXPECT().Add(mock.Anything, mock.Anything).Return(release.ErrRollbackKnown).Times(times)
		return s
	}
	r.marks = []model.Mark{{ID: bson.NewObjectID(), Kind: model.KindHold, SHA: sha("a"), RollbackID: "one"}}
	assert.Equal(t, []int{1, 1, 1, 1, 1, 1, 1, 1}, atOnce(t, delivered(r, nil, 7), "one"))
	r.marks = nil
	assert.Equal(t, []int{0, 0, 0, 0, 0, 0, 0, 0}, atOnce(t, delivered(r, release.ErrRollbackKnown, 8), "one"), "cleared stays cleared")
	r.marks = []model.Mark{{ID: bson.NewObjectID(), Kind: model.KindHold, SHA: sha("a"), RollbackID: "two"}}
	assert.Equal(t, []int{1, 1, 1, 1, 1, 1, 1, 1}, atOnce(t, delivered(r, nil, 7), "two"), "another rollback has its own hold")
}
