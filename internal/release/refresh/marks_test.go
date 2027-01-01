package refresh_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/tenant"
)

func TestMarks_HoldAndApprove(t *testing.T) {
	r := records{line: stored{lineAt("0")}, tasks: demoTasks()}
	gh := newBranch()
	gh.add("a", "chore: no task")
	gh.add("b", "feat: only production can tell (DEMO-1)")
	got, a := reread(t, &r, gh)
	assert.Empty(t, got)
	assert.Equal(t, release.ReasonNoTask, a.Blocked.Reason)

	m := approves(t, r, "aaaaaaa", " read  by me ")
	assert.Equal(t, []string{sha("a"), "read by me"}, []string{m.SHA, m.Reason})
	r.marks = []model.Mark{m}
	offers(t, r, "a")
	second := approves(t, r, sha("b"), "S3 can only be checked on production")
	r.marks = []model.Mark{m, second}
	offers(t, r, "b")

	first := holds(t, r, agent("worker"), "count the rows first")
	indexes := holds(t, r, agent("worker"), "and the indexes")
	r.marks = []model.Mark{m, second, first, indexes}
	a = offers(t, r, "a")
	assert.Equal(t, release.ReasonHold, a.Blocked.Reason)

	theirs := holds(t, r, owner(), "not before Monday")
	for _, mine := range []model.Mark{theirs, m} {
		s := newSite(t, r)
		s.has(mine)
		_, err := s.svc.ClearOfAgent(agent("worker"), project, mine.ID.Hex())
		require.ErrorIs(t, err, release.ErrPersonsMark, "a hold and an approval of the owner")
	}
	clears(t, r, owner(), theirs, "Alice", false)

	s := newSite(t, r)
	other := bson.NewObjectID()
	s.marks.EXPECT().Get(mock.Anything, other, first.ID).Return(nil, release.ErrNoMark).Once()
	_, err := s.svc.ClearOfAgent(agent("worker"), other, first.ID.Hex())
	require.ErrorIs(t, err, release.ErrNoMark, "another project")

	extra := holds(t, r, agent("worker"), "wait")
	s = newSite(t, r)
	s.has(extra)
	s.has(extra) // Clear reads it again
	s.ends(extra, "worker", false)
	_, err = s.svc.ClearOfAgent(agent("worker"), project, extra.ID.Hex())
	require.NoError(t, err)

	assert.Equal(t, "worker", first.ByName)
	clears(t, r, owner(), first, "Alice", false)
	r.marks = []model.Mark{m, second, indexes}
	a = offers(t, r, "a")
	assert.Equal(t, "and the indexes", a.Blocked.Detail, "the other hold is still open")
	require.Len(t, newSite(t, r).state().Marks, 3)
	clears(t, r, owner(), indexes, "Alice", false)
	r.marks = []model.Mark{m, second}
	offers(t, r, "b")

	s = newSite(t, r)
	s.marks.EXPECT().Get(mock.Anything, project, first.ID).Return(nil, release.ErrNoMark).Once()
	_, err = s.svc.Clear(owner(), project, first.ID.Hex())
	require.ErrorIs(t, err, release.ErrNoMark, "cleared already")
	clears(t, r, owner(), m, "Alice", true) // an approval can be withdrawn
	r.marks = []model.Mark{second}
	a = offers(t, r, "")
	assert.Equal(t, release.ReasonNoTask, a.Blocked.Reason)
}

func TestMarks_Refusals(t *testing.T) {
	_, err := newSite(t, records{}).svc.Hold(alice(), project, sha("a"), "x")
	require.Error(t, err, "nothing is known of the project yet")

	r := records{line: stored{lineAt("0")}}
	r.line.Checks = nil
	gh := newBranch()
	gh.add("a", "chore: x")
	r.line = read(t, r, gh)
	s := newSite(t, r)
	for name, in := range map[string][2]string{
		"no reason": {sha("a"), "  "}, "long reason": {sha("a"), strings.Repeat("x", 301)},
		"short sha": {"aaa", "x"}, "not after production": {sha("0"), "x"},
	} {
		_, err = s.svc.Hold(alice(), project, in[0], in[1])
		require.Error(t, err, name)
	}
	hold := holds(t, r, alice(), "x")
	s = newSite(t, r)
	bobs := mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "bob" })
	s.marks.EXPECT().Get(bobs, project, hold.ID).Return(nil, release.ErrNoMark).Once()
	_, err = s.svc.Clear(tenant.Set(context.Background(), "bob"), project, hold.ID.Hex())
	require.ErrorIs(t, err, release.ErrNoMark)
	other := bson.NewObjectID()
	s.marks.EXPECT().Get(mock.Anything, other, hold.ID).Return(nil, release.ErrNoMark).Once()
	_, err = s.svc.Clear(alice(), other, hold.ID.Hex())
	require.ErrorIs(t, err, release.ErrNoMark, "another project")
}
