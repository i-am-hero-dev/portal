package refresh_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	releasemocks "iamhero.dev/internal/release/mocks"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/internal/release/service"
	servicemocks "iamhero.dev/internal/release/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// ofAlice is a context of the tenant that asks.
var ofAlice = mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "alice" })

// queried are the mocks of one question; each query is expected with its exact arguments.
type queried struct {
	lines      *releasemocks.Lines
	marks      *releasemocks.Marks
	steps      *releasemocks.Steps
	tasks      *servicemocks.Tasks
	verdicts   *servicemocks.Verdicts
	deliveries *servicemocks.Deliveries
	asked      []bson.ObjectID // the projects whose repos were asked for
	svc        *service.Service
}

func newQueried(t *testing.T) *queried {
	q := &queried{lines: releasemocks.NewLines(t), marks: releasemocks.NewMarks(t), steps: releasemocks.NewSteps(t),
		tasks: servicemocks.NewTasks(t), verdicts: servicemocks.NewVerdicts(t), deliveries: servicemocks.NewDeliveries(t)}
	var err error
	q.svc, err = service.New(&service.Config{
		Lines: q.lines, All: releasemocks.NewAllLines(t), Marks: q.marks, Steps: q.steps, Uses: servicemocks.NewRepoUses(t),
		Tasks: q.tasks, Verdicts: q.verdicts, Deliveries: q.deliveries, Logger: zap.NewNop(),
		Repos: func(_ context.Context, id bson.ObjectID) ([]string, error) {
			q.asked = append(q.asked, id)
			return []string{"acme/app"}, nil
		},
	}, "")
	require.NoError(t, err)
	return q
}

// Commits of tasks and two without one: a task that was sent back and then got an ok on
// a commit that is not on the line, and one known only by a review of a commit.
func TestQueries_OfTheCandidate(t *testing.T) {
	q := newQueried(t)
	at := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	l := lineAt("0")
	l.Commits = []model.Commit{
		{SHA: sha("a"), Keys: []string{"DEMO-2", "DEMO-1"}, At: at.Add(-time.Hour)},
		{SHA: sha("b"), Keys: []string{"DEMO-1"}, At: at},
		{SHA: sha("c"), At: at.Add(time.Hour)},
		{SHA: sha("d"), At: at},
	}
	shas := []string{sha("a"), sha("b"), sha("c"), sha("d")}
	one, two, seven := taskIDs["DEMO-1"], taskIDs["DEMO-2"], taskIDs["DEMO-7"]
	all := []bson.ObjectID{one, two, seven}
	refusal, elsewhere := back("DEMO-1", "a"), ok("DEMO-1", "f")
	refusal.CreatedAt, elsewhere.CreatedAt = at, at.Add(time.Minute)

	q.lines.EXPECT().Get(ofAlice, project).Return(l, nil).Once()
	q.deliveries.EXPECT().PullsWithCommits(ofAlice, shas).Return([]deliverymodel.Delivery{recordOf("DEMO-1")}, nil).Once()
	q.tasks.EXPECT().NamesByKeys(ofAlice, []string{"DEMO-1", "DEMO-2"}).Return(demoTasks(), nil).Once()
	since := mock.MatchedBy(func(got time.Time) bool { return got.Equal(at.Add(-24 * time.Hour)) })
	q.verdicts.EXPECT().ReviewedAt(ofAlice, []string{sha("c"), sha("d")}, since).Return([]bson.ObjectID{seven}, nil).Once()
	q.tasks.EXPECT().NamesByIDs(ofAlice, []bson.ObjectID{seven}).Return([]*taskmodel.Task{task("DEMO-7")}, nil).Once()
	q.deliveries.EXPECT().PullsByTasks(ofAlice, []bson.ObjectID{two, seven}).Return(nil, nil).Once()
	q.verdicts.EXPECT().Verdicts(ofAlice, all).Return([]*taskmodel.Comment{refusal, elsewhere}, nil).Once()
	q.verdicts.EXPECT().CommitVerdicts(ofAlice, all).Return(nil, nil).Once()
	q.verdicts.EXPECT().HandedOver(ofAlice, []bson.ObjectID{one}).Return(nil, nil).Once()
	q.marks.EXPECT().Open(ofAlice, project, shas).Return(nil, nil).Once()
	q.steps.EXPECT().Last(ofAlice, project, model.StepTag).Return(nil, nil).Once()
	q.steps.EXPECT().Last(ofAlice, project, model.StepDeploy).Return(nil, nil).Once()

	_, err := q.svc.Candidate(alice(), project)
	require.NoError(t, err)
	assert.Equal(t, []bson.ObjectID{project}, q.asked)
}

func TestQueries_OfTheClosingRule(t *testing.T) {
	q := newQueried(t)
	id := taskIDs["DEMO-1"]
	q.deliveries.EXPECT().Find(ofAlice, id).Return(recordWith("a"), nil).Once()
	q.deliveries.EXPECT().DeployedRepos(ofAlice, project, []string(nil)).Return(nil, nil).Once()
	q.verdicts.EXPECT().LastHandOver(ofAlice, id).Return(handOver("DEMO-1", time.Now(), "a"), nil).Once()
	q.verdicts.EXPECT().Verdicts(ofAlice, []bson.ObjectID{id}).Return([]*taskmodel.Comment{ok("DEMO-1", "f")}, nil).Once()
	q.verdicts.EXPECT().HandedOver(ofAlice, []bson.ObjectID{id}).Return(nil, nil).Once()
	q.deliveries.EXPECT().HoldingAny(ofAlice, []string{sha("f"), sha("a")}).Return(nil, nil).Once()
	require.Error(t, q.svc.MayClose(alice(), inReview()))
	assert.Equal(t, []bson.ObjectID{project}, q.asked)
}

func TestQueries_OfTheOpenPulls(t *testing.T) {
	q := newQueried(t)
	recs := []deliverymodel.Delivery{recordOf("DEMO-2", pull(2, "hero/DEMO-2", "b")), recordOf("DEMO-1", pull(1, "hero/DEMO-1", "a"))}
	q.deliveries.EXPECT().WithOpenPRs(ofAlice, project).Return(recs, nil).Once()
	q.verdicts.EXPECT().Verdicts(ofAlice, []bson.ObjectID{taskIDs["DEMO-2"], taskIDs["DEMO-1"]}).Return(nil, nil).Once()
	got, err := q.svc.OpenPulls(alice(), project)
	require.NoError(t, err)
	assert.Len(t, got, 2)
}

func TestQueries_OfTheStatus(t *testing.T) {
	q := newQueried(t)
	l := lineAt("0")
	l.Heads, l.Commits = []string{sha("a")}, []model.Commit{{SHA: sha("a"), OnBranch: true}}
	q.lines.EXPECT().Get(ofAlice, project).Return(l, nil).Once()
	q.deliveries.EXPECT().WithCommits(ofAlice, []string{sha("a")}).Return(nil, nil).Once()
	q.deliveries.EXPECT().DeployedAs(ofAlice, project, deliverymodel.EnvProduction, sha("a")).Return(nil, nil).Once()
	q.steps.EXPECT().Of(ofAlice, project, sha("a")).Return(nil, nil).Once()
	_, err := q.svc.Status(alice(), project, sha("a")[:8])
	require.NoError(t, err)
}

// A marker without an id looks for the hold on the first commit after production alone.
func TestQueries_OfTheHoldOfARollback(t *testing.T) {
	s := newSite(t, records{})
	s.releasedBy(project)
	marks := releasemocks.NewMarks(t)
	s.cfg.Marks = marks
	s.build("")
	held := []model.Mark{{Kind: model.KindHold, ByType: actor.TypeSystem}}
	marks.EXPECT().Open(ofAlice, project, []string{sha("a")}).Return(held, nil).Once()
	s.lines.EXPECT().SetProduction(ofAlice, project, "acme/app", sha("0"), mock.Anything).Return(nil).Once()
	_, n, err := s.svc.RolledBack(alice(), &release.Rollback{Repo: "acme/app", SHA: sha("0"), Off: []string{sha("b"), sha("a")}})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
}
