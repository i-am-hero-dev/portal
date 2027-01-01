package refresh_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	refreshmocks "iamhero.dev/internal/release/refresh/mocks"
)

// readStep expects one read of the branch over the prepared line and returns the activity
// and the line that it writes.
func readStep(t *testing.T, r records, gh *mainBranch) (*site, func() *model.Line) {
	s := newSite(t, r)
	listed := *r.line.Line
	listed.Commits, listed.Heads = nil, slices.Clone(listed.Heads)
	s.all.EXPECT().OfRepo(mock.Anything, "acme/app").Return([]model.Line{listed}, nil).Once()
	s.all.EXPECT().AddHead(mock.Anything, "acme/app", gh.branch.Head).Return(true, nil).Maybe()
	var saved *model.Line
	s.lines.EXPECT().SaveRead(mock.Anything, mock.MatchedBy(func(l *model.Line) bool { return l.ProjectID == project })).
		Run(func(_ context.Context, l *model.Line) { saved = l }).Return(nil).Maybe()
	return s, func() *model.Line { return saved }
}

// read is what one read of the branch writes over the prepared line, with the heads that
// the webhook told of since.
func read(t *testing.T, r records, gh *mainBranch) stored {
	t.Helper()
	if len(gh.pushed) > 0 {
		l := *r.line.Line
		l.Heads = append(slices.Clone(l.Heads), gh.pushed...)
		r.line, gh.pushed = stored{&l}, nil
	}
	s, saved := readStep(t, r, gh)
	require.NoError(t, s.activity(gh.github(t), demoProjects(t)).Read(context.Background(), "acme/app"))
	require.NotNil(t, saved(), "the read is stored")
	return stored{saved()}
}

func demoProjects(t *testing.T) *refreshmocks.Projects {
	m := refreshmocks.NewProjects(t)
	m.EXPECT().ProjectKey(mock.Anything, project).Return("DEMO", nil).Maybe()
	return m
}

// reread reads the branch over the line of r, takes what was written as the line of the
// next step and asks.
func reread(t *testing.T, r *records, gh *mainBranch) (string, *release.Answer) {
	t.Helper()
	r.line = read(t, *r, gh)
	return ask(t, *r)
}
