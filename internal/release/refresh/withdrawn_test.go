package refresh_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
)

// noTasks is main with a and b, which name no task.
func noTasks(t *testing.T) records {
	r, gh := released()
	gh.add("a", "chore: no task")
	gh.add("b", "chore: none either")
	r.line = read(t, r, gh)
	return r
}

// gated expects the approval of a run, which needs the gate of the commit.
func gated(letter string) func(*model.Mark) bool {
	return func(m *model.Mark) bool { return m.Kind == model.KindApproval && m.RunGate && m.SHA == sha(letter) }
}

// runApproves is a run that nobody said no to.
func runApproves(t *testing.T, r records, letter, reason string) model.Mark {
	t.Helper()
	s := newSite(t, r)
	s.marks.EXPECT().Withdrawn(mock.Anything, project, sha(letter)).Return(false, nil).Once()
	s.adds(gated(letter))
	m, err := s.svc.ApproveOfAgent(agent("orchestrator"), project, sha(letter), reason)
	require.NoError(t, err)
	return *m
}

// runIsRefused is a run after a person said no: nothing is stored.
func runIsRefused(t *testing.T, r records, letter string) {
	t.Helper()
	s := newSite(t, r)
	s.marks.EXPECT().Withdrawn(mock.Anything, project, sha(letter)).Return(true, nil).Once()
	_, err := s.svc.ApproveOfAgent(agent("orchestrator"), project, sha(letter), "read again")
	require.ErrorIs(t, err, release.ErrPersonSaidNo)
}

func TestApproveOfAgent(t *testing.T) {
	r := noTasks(t)
	first := approves(t, r, sha("a"), "read")
	clears(t, r, agent("orchestrator"), first, "orchestrator", false) // an agent withdrew it
	m := runApproves(t, r, "a", "read again")
	clears(t, r, owner(), m, "Alice", true)
	runIsRefused(t, r, "a")
	runApproves(t, r, "b", "another commit")

	held := holds(t, r, owner(), "wait")
	clears(t, r, owner(), held, "Alice", false)
	runApproves(t, r, "b", "the end of a hold is not a no")
	approves(t, r, sha("a"), "read it now") // the owner approves as before
}

// Who withdrew it was not stored before: the storage counts that as a person.
func TestApproveOfAgent_WithdrawnByNobodyKnown(t *testing.T) {
	runIsRefused(t, noTasks(t), "a")
}

// closed is an approval that has the gate and was ended.
func closed(letter string) *model.Mark {
	at := time.Now()
	return &model.Mark{ID: bson.NewObjectID(), Kind: model.KindApproval, SHA: sha(letter), RunGate: true, ClearedAt: &at}
}

func TestApproveOfAgent_WithdrawnAtTheSameMoment(t *testing.T) {
	// A person withdraws the open approval right after the run looked whether somebody had:
	// the gate is taken by then, so the approval is never there.
	s := newSite(t, noTasks(t))
	s.marks.EXPECT().Withdrawn(mock.Anything, project, sha("a")).Return(false, nil).Once()
	s.marks.EXPECT().Add(mock.Anything, mock.MatchedBy(gated("a"))).Return(release.ErrGateTaken).Once()
	s.marks.EXPECT().Gate(mock.Anything, project, sha("a")).Return(closed("a"), nil).Once()
	_, err := s.svc.ApproveOfAgent(agent("orchestrator"), project, sha("a"), "read too")
	require.ErrorIs(t, err, release.ErrPersonSaidNo)
}

// An agent ends the approval that had the gate between the insert and the look at it.
func TestApproveOfAgent_TheGateIsFreeAgain(t *testing.T) {
	s := newSite(t, noTasks(t))
	s.marks.EXPECT().Withdrawn(mock.Anything, project, sha("a")).Return(false, nil).Once()
	s.marks.EXPECT().Add(mock.Anything, mock.MatchedBy(gated("a"))).Return(release.ErrGateTaken).Once()
	s.marks.EXPECT().Gate(mock.Anything, project, sha("a")).Return(nil, release.ErrNoMark).Once()
	s.adds(gated("a"))
	_, err := s.svc.ApproveOfAgent(agent("orchestrator"), project, sha("a"), "read")
	require.NoError(t, err)
}

// The "no" of a person ends what a run approved too, and a run approves once.
func TestWithdraw_EndsTheApprovalOfTheRun(t *testing.T) {
	r := noTasks(t)
	mine := approves(t, r, sha("a"), "read")
	first := runApproves(t, r, "a", "read too")

	s := newSite(t, r)
	s.marks.EXPECT().Withdrawn(mock.Anything, project, sha("a")).Return(false, nil).Once()
	s.marks.EXPECT().Add(mock.Anything, mock.MatchedBy(gated("a"))).Return(release.ErrGateTaken).Once()
	s.marks.EXPECT().Gate(mock.Anything, project, sha("a")).Return(&first, nil).Once()
	again, err := s.svc.ApproveOfAgent(agent("orchestrator"), project, sha("a"), "and again")
	require.NoError(t, err)
	assert.Equal(t, first.ID, again.ID)

	s = newSite(t, r)
	s.has(mine)
	refuses := func(m model.Mark, gate *model.Mark) {
		s.marks.EXPECT().Clear(mock.Anything, project, m.ID, mock.Anything, mock.Anything, true).Return(nil, release.ErrGateTaken).Once()
		s.marks.EXPECT().Gate(mock.Anything, project, sha("a")).Return(gate, nil).Once()
	}
	open := first
	ended := closed("a")
	refuses(mine, &open) // the run's approval has the gate: it ends first and keeps it
	s.ends(open, "Alice", true)
	refuses(mine, ended)
	s.ends(mine, "Alice", false)
	_, err = s.svc.Clear(owner(), project, mine.ID.Hex())
	require.NoError(t, err)

	for range 2 { // the owner may change their mind, twice
		m := approves(t, r, sha("a"), "read it again")
		s = newSite(t, r)
		s.has(m)
		refuses(m, ended) // an earlier "no" has the gate, for good
		s.ends(m, "Alice", false)
		_, err = s.svc.Clear(owner(), project, m.ID.Hex())
		require.NoError(t, err)
	}
	runIsRefused(t, r, "a")
}
