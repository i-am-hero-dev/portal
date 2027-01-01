package refresh_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	releasemocks "iamhero.dev/internal/release/mocks"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/internal/release/refresh"
	"iamhero.dev/internal/release/service"
	servicemocks "iamhero.dev/internal/release/service/mocks"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

func sha(letter string) string { return strings.Repeat(letter, 40) }

var project = bson.NewObjectID()

func alice() context.Context { return tenant.Set(context.Background(), "alice") }

func owner() context.Context {
	return actor.Set(alice(), actor.Actor{ID: "alice", Type: actor.TypeUser, Name: "Alice"})
}

func agent(name string) context.Context {
	return actor.Set(alice(), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: name})
}

// site is the release service of one step: its mocks return the prepared records, and a
// write that the test does not expect fails it.
type site struct {
	t       *testing.T
	svc     *service.Service
	cfg     *service.Config
	lines   *releasemocks.Lines
	all     *releasemocks.AllLines
	marks   *releasemocks.Marks
	steps   *releasemocks.Steps
	uses    *servicemocks.RepoUses
	started []string
	saved   *[]model.Step // by the check runs that finished
}

func newSite(t *testing.T, r records) *site {
	s := &site{t: t, lines: releasemocks.NewLines(t), all: releasemocks.NewAllLines(t),
		marks: releasemocks.NewMarks(t), steps: releasemocks.NewSteps(t), uses: servicemocks.NewRepoUses(t)}
	r.line.returnedBy(s.lines)
	r.marksReturnedBy(s.marks)
	r.stepsReturnedBy(s.steps)
	s.cfg = &service.Config{
		Lines: s.lines, All: s.all, Marks: s.marks, Steps: s.steps, Uses: s.uses, Logger: zap.NewNop(),
		Tasks: r.tasksMock(t), Verdicts: r.verdictsMock(t), Deliveries: r.deliveriesMock(t),
		Repos:   func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/app", "acme/lib"}, nil },
		Refresh: func(_ context.Context, repo string) error { s.started = append(s.started, repo); return nil },
	}
	s.build(r.running)
	return s
}

// build makes the service again after the test changed its config.
func (s *site) build(running string) {
	var err error
	s.svc, err = service.New(s.cfg, running)
	require.NoError(s.t, err)
}

// releasedBy has the projects that release acme/app.
func (s *site) releasedBy(projects ...bson.ObjectID) {
	var uses []tasktier.RepoUse
	for _, id := range projects {
		uses = append(uses, tasktier.RepoUse{TenantID: "alice", ProjectID: id, Repo: "acme/app"})
	}
	of := mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "alice" })
	s.uses.EXPECT().ListTenant(of).Return(uses, nil).Maybe()
}

// state is the answer from the prepared records.
func (s *site) state() *release.State {
	st, err := s.svc.Candidate(alice(), project)
	require.NoError(s.t, err)
	return st
}

// ask is the first letter of the candidate, "" = none, and the answer.
func ask(t *testing.T, r records) (string, *release.Answer) {
	t.Helper()
	a := newSite(t, r).state().Answer
	if a.Candidate == nil {
		return "", &a
	}
	return a.Candidate.SHA[:1], &a
}

// offers asserts the candidate of the prepared records.
func offers(t *testing.T, r records, candidate string) *release.Answer {
	t.Helper()
	got, a := ask(t, r)
	assert.Equal(t, candidate, got)
	return a
}

// activity is the reader of branches over the site and the GitHub of this step.
func (s *site) activity(gh release.GitHub, projects refresh.Projects) *refresh.Activity {
	return &refresh.Activity{Lines: s.lines, All: s.all, GitHub: gh, Projects: projects, Heads: s.svc, Log: zap.NewNop()}
}
