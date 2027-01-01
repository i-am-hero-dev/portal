package refresh

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	releasemocks "iamhero.dev/internal/release/mocks"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/internal/release/refresh/mocks"
	"iamhero.dev/pkg/utc"
)

// checkRuns is what GitHub answers about the checks, and which commits were asked about.
type checkRuns struct {
	asked  []string
	found  []model.Check
	at     map[string][]model.Check // of one commit, instead of found
	failAt []string
	err    error
}

func (r *checkRuns) answer(_ context.Context, sha string) ([]model.Check, error) {
	r.asked = append(r.asked, sha)
	if slices.Contains(r.failAt, sha) {
		return nil, r.err
	}
	if own, ok := r.at[sha]; ok {
		return own, nil
	}
	return r.found, nil
}

func (r *checkRuns) repo(t *testing.T) *releasemocks.Repo {
	repo := releasemocks.NewRepo(t)
	repo.EXPECT().Checks(mock.Anything, mock.Anything).RunAndReturn(r.answer).Maybe()
	return repo
}

// storedLine is the line as it is kept, and the heads of its pull requests.
type storedLine struct {
	line  model.Line
	heads map[string]string
}

func commitID(i int) string { return fmt.Sprintf("%040x", i) }

// read reads n commits, each once the head, over what is stored, and stores them.
func (s *storedLine) read(t *testing.T, r *checkRuns, n int) []model.Commit {
	t.Helper()
	l := &model.Line{}
	commits := make([]model.Commit, n)
	for i := range commits {
		commits[i] = model.Commit{SHA: commitID(i), OnBranch: true}
		l.Heads = append(l.Heads, commits[i].SHA)
	}
	r.asked = nil
	lines := releasemocks.NewLines(t)
	lines.EXPECT().Get(mock.Anything, l.ProjectID).Return(&s.line, nil).Once()
	heads := mocks.NewHeads(t)
	heads.EXPECT().PullHeads(mock.Anything, mock.MatchedBy(func(in *model.Line) bool {
		return in.ProjectID == l.ProjectID && len(in.Commits) == n
	})).Return(s.heads, nil).Maybe()
	require.NoError(t, (&Activity{Lines: lines, Heads: heads, Log: zap.NewNop()}).readChecks(context.Background(), r.repo(t), l, commits))
	s.line.Commits = commits
	return commits
}

func testsRan(conclusion string) []model.Check {
	return []model.Check{{Name: "tests", Status: "completed", Conclusion: conclusion}}
}

func TestReadChecks_OlderCommits(t *testing.T) {
	const n = model.MaxChecked + 10
	s, r := &storedLine{}, &checkRuns{found: testsRan("success")}

	// Nothing is stored: the older ones are read too.
	for i, c := range s.read(t, r, n) {
		assert.True(t, c.ChecksRead, i)
	}
	assert.Len(t, r.asked, n)

	// What was read is kept, and not asked for again soon.
	r.found = testsRan("failure")
	got := s.read(t, r, n)
	assert.Len(t, r.asked, model.MaxChecked)
	assert.Equal(t, testsRan("success"), got[9].Checks)
	assert.Equal(t, testsRan("failure"), got[10].Checks)

	// Read long ago, stored before the time was kept, and a check that finished
	// since; a note from before the last read asks for nothing.
	s.line.Commits[5].ChecksAt = utc.Now().Add(-checksKept)
	s.line.Commits[6].ChecksAt = time.Time{}
	s.line.CheckNotes = []model.CheckNote{{SHA: commitID(3), At: utc.Now()}, {SHA: commitID(4), At: utc.Now().Add(-time.Hour)}}
	got = s.read(t, r, n)
	assert.Equal(t, []string{commitID(3), commitID(6), commitID(5)}, r.asked[model.MaxChecked:])
	assert.Equal(t, testsRan("failure"), got[3].Checks)
	assert.Equal(t, testsRan("success"), got[4].Checks)
	assert.WithinDuration(t, utc.Now(), got[5].ChecksAt, time.Minute)
}

// One read asks for a limited number; the next one goes on with the rest. A check
// that finished is asked for at once.
func TestReadChecks_EveryOlderCommitGetsItsTurn(t *testing.T) {
	const n = model.MaxChecked + 2*model.MaxCheckedOlder
	s, r := &storedLine{}, &checkRuns{}
	s.line.CheckNotes = []model.CheckNote{{SHA: commitID(1), At: utc.Now()}}
	got := s.read(t, r, n)
	assert.Len(t, r.asked, model.MaxChecked+model.MaxCheckedOlder+1)
	assert.True(t, got[1].ChecksRead)
	assert.False(t, got[0].ChecksRead)
	s.line.CheckNotes = nil
	got = s.read(t, r, n)
	assert.Len(t, r.asked, model.MaxChecked+model.MaxCheckedOlder-1)
	assert.True(t, got[0].ChecksRead)
}

// GitHub fails about one older commit: the rest is read, and what is known of it
// stays, unless a check of it finished since.
func TestReadChecks_AnOlderCommitThatCannotBeRead(t *testing.T) {
	const n = model.MaxChecked + 2
	s, r := &storedLine{}, &checkRuns{found: testsRan("success")}
	s.read(t, r, n)
	r.failAt, r.err = []string{commitID(0), commitID(1)}, errors.New("bad gateway")
	s.line.Commits[1].ChecksAt = utc.Now().Add(-checksKept)
	s.line.CheckNotes = []model.CheckNote{{SHA: commitID(0), At: utc.Now()}}
	got := s.read(t, r, n)
	assert.Len(t, r.asked, n)
	assert.False(t, got[0].ChecksRead, "a new run may have failed")
	assert.Equal(t, testsRan("success"), got[1].Checks)
	assert.WithinDuration(t, utc.Now().Add(-checksKept), got[1].ChecksAt, time.Minute, "they are as old as before")
	assert.WithinDuration(t, utc.Now(), got[1].ChecksTried, time.Minute)
	s.line.CheckNotes = nil
	s.read(t, r, n)
	assert.NotContains(t, r.asked, commitID(1), "not again soon")

	// Never read and failing: it goes to the end of the queue and is asked again.
	got[1].Checks, got[1].ChecksRead, got[1].ChecksAt = nil, false, time.Time{}
	s.line.Commits = got
	for range 2 {
		got = s.read(t, r, n)
		assert.Contains(t, r.asked, commitID(1))
		assert.True(t, got[1].ChecksAt.IsZero())
		assert.False(t, got[1].ChecksAsked().IsZero())
	}

	limited := mocks.NewRateLimited(t)
	limited.EXPECT().Error().Return("rate limit").Maybe()
	r.err = limited
	assert.ErrorIs(t, (&Activity{Log: zap.NewNop()}).readOlder(context.Background(), r.repo(t), &model.Line{}, nil, &got[0], "", utc.Now()), r.err)
}
