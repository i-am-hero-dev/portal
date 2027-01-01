package refresh_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	releasemocks "iamhero.dev/internal/release/mocks"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/internal/release/refresh"
	refreshmocks "iamhero.dev/internal/release/refresh/mocks"
)

// kept are the steps that the database gives the tags and the tests in one read.
type kept struct {
	of     map[string][]model.Step // by commit
	last   *model.Step             // the last start of the tests
	starts []model.Step            // all starts of the tests
	after  []model.Step            // starts of the tests after the one at the candidate
	tags   []model.Step            // tags after the failed one
}

// mock returns the prepared steps and captures what is saved.
func (k kept) mock(t *testing.T, saved *[]model.Step, fail *error) *releasemocks.Steps {
	m, any := releasemocks.NewSteps(t), mock.Anything
	for commit, steps := range k.of {
		m.EXPECT().Of(any, project, commit).Return(slices.Clone(steps), nil).Maybe()
	}
	m.EXPECT().Of(any, project, any).Return(nil, nil).Maybe()
	m.EXPECT().Last(any, project, model.StepTests).Return(k.last, nil).Maybe()
	m.EXPECT().Since(any, project, model.StepTests, time.Time{}).Return(slices.Clone(k.starts), nil).Maybe()
	m.EXPECT().Since(any, project, model.StepTests, any).Return(k.after, nil).Maybe()
	m.EXPECT().Since(any, project, model.StepTag, any).Return(k.tags, nil).Maybe()
	m.EXPECT().Save(any, any).RunAndReturn(func(ctx context.Context, st *model.Step) error {
		require.NoError(t, ctx.Err(), "stored also when the waiter stops")
		*saved = append(*saved, *st)
		if fail == nil {
			return nil
		}
		err := *fail
		*fail = nil
		return err
	}).Maybe()
	return m
}

// acting is one read of the branch that may tag and start tests.
type acting struct {
	kept
	ctx      context.Context // nil = none that ends
	tagger   release.Tagger  // nil = tags are off
	tagRepos []string        // nil = acme/app
	tester   release.Tester  // nil = tests are off
	workflow map[string]string
	saveFail error // of the first write of a step
}

// run reads the branch. The candidate is judged from the prepared records and the line
// that this read writes. It returns that line and the steps that are saved.
func (a acting) run(t *testing.T, r records, gh *mainBranch) (stored, []model.Step) {
	t.Helper()
	if len(gh.pushed) > 0 {
		l := *r.line.Line
		l.Heads = append(slices.Clone(l.Heads), gh.pushed...)
		r.line, gh.pushed = stored{&l}, nil
	}
	s, line := readStep(t, r, gh)
	var saved []model.Step
	var fail *error
	if a.saveFail != nil {
		fail = &a.saveFail
	}
	steps := a.kept.mock(t, &saved, fail)
	candidates := refreshmocks.NewCandidates(t)
	candidates.EXPECT().Candidate(mock.Anything, project).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*release.State, error) {
		after := r
		after.line = stored{line()}
		return newSite(t, after).svc.Candidate(ctx, id)
	}).Maybe()
	act := s.activity(gh.github(t), demoProjects(t))
	if a.tagger != nil {
		repos := a.tagRepos
		if repos == nil {
			repos = []string{"acme/app"}
		}
		act.Tags = &refresh.Tags{Repos: repos, Candidates: candidates, Steps: steps, GitHub: a.tagger}
	}
	if a.tester != nil {
		workflows := a.workflow
		if workflows == nil {
			workflows = map[string]string{"acme/app": "main-tests.yml"}
		}
		act.Tests = &refresh.Tests{Workflows: workflows, Candidates: candidates, Steps: steps, GitHub: a.tester}
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	require.NoError(t, act.Read(ctx, "acme/app"))
	return stored{line()}, saved
}
