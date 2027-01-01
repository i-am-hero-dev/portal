package reaction

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

var (
	shaA = strings.Repeat("a1", 20)
	shaB = strings.Repeat("b2", 20)
	noon = time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
)

// world is everything the planner reads, in memory.
type world struct {
	beforeStore func() // another plan is faster
	delivery.Storage
	every     bool
	gates     bool
	reactions []tasktier.Reaction
	pending   bool // the tier is still read
	repos     []string
	commits   map[string][]Commit // by repo
	asked     []string            // repos a commit was looked for in
	report    *taskmodel.Comment
	record    *deliverymodel.Delivery
	stored    []*Record
	noted     []string                 // commits that a report without a hand-over names
	others    []deliverymodel.Delivery // the records of other tasks
	lost      map[string]error         // commits that GitHub cannot be asked about now
	offMain   bool                     // the default branch has none of the commits
	gone      []string                 // commits that a force push took from the default branch
	apart     []string                 // commits of a branch that was made before all others
}

func (w *world) ReviewEvery(context.Context, bson.ObjectID) (bool, error) { return w.every, nil }
func (w *world) Repos(context.Context, bson.ObjectID) ([]string, error)   { return w.repos, nil }
func (w *world) Reactions(context.Context, *taskmodel.Task) ([]tasktier.Reaction, bool, error) {
	if w.pending {
		return nil, w.gates, ErrTierPending
	}
	return w.reactions, w.gates, nil
}

func (w *world) LastHandOver(context.Context, bson.ObjectID) (*taskmodel.Comment, error) {
	return w.report, nil
}

func (w *world) Reported(context.Context, bson.ObjectID) ([]string, error) {
	return append(reportedIn(w.report), w.noted...), nil
}

func (w *world) Find(_ context.Context, _ bson.ObjectID) (*deliverymodel.Delivery, error) {
	if w.record == nil {
		return nil, delivery.ErrNotFound
	}
	if w.record.TaskKey == "" {
		w.record.TaskKey = "DEMO-1"
	}
	return w.record, nil
}

func (w *world) Holding(context.Context, string) ([]deliverymodel.Delivery, error) {
	return w.others, nil
}

func (w *world) WithHead(ctx context.Context, sha string) ([]deliverymodel.Delivery, error) {
	return w.Holding(ctx, sha)
}

func (w *world) HoldingAny(context.Context, []string) ([]deliverymodel.Delivery, error) {
	return w.others, nil
}

func (w *world) Request(_ context.Context, r *Record) (*Record, bool, error) {
	if w.beforeStore != nil {
		w.beforeStore()
	}
	for i, have := range w.stored {
		if have.TaskID == r.TaskID && have.SHA == r.SHA && have.Review == r.Review && have.ForRelease == r.ForRelease {
			if v := have.Verdict; v != nil && v.Foreign {
				if !have.Finished {
					return have, false, errFinishing
				}
				w.stored[i] = r
				return r, true, nil
			}
			have.Stale, have.Holds, have.Left = false, Strictest(have.Holds, r.Holds), append(have.Left, r.Left...)
			have.Skipped = append(have.Skipped, r.Skipped...)
			return have, false, nil
		}
	}
	w.stored = append(w.stored, r)
	return r, true, nil
}

func (w *world) ByTask(context.Context, bson.ObjectID) ([]Record, error) {
	out := make([]Record, 0, len(w.stored))
	for _, r := range w.stored {
		out = append(out, *r)
	}
	return out, nil
}

func (w *world) Retire(_ context.Context, _ bson.ObjectID, repo string, keep []string) error {
	for _, r := range w.stored {
		r.Stale = r.Stale || (!r.ForRelease && r.Repo == repo && !slices.Contains(keep, r.SHA))
	}
	return nil
}

type finder struct{ w *world }

func (f finder) Find(_ context.Context, _, repo, sha string) (Commit, error) {
	f.w.asked = append(f.w.asked, repo)
	if err := f.w.lost[sha]; err != nil {
		return Commit{}, err
	}
	for _, c := range f.w.commits[repo] {
		if SameCommit(c.SHA, sha) {
			return c, nil
		}
	}
	return Commit{}, ErrNoCommit
}

func (w *world) planner() *Planner {
	return &Planner{Commits: finder{w}, Settings: w, Tiers: w, Reports: w, Deliveries: w, Store: w}
}

func handOver(refs ...taskmodel.CommitRef) *taskmodel.Comment {
	return &taskmodel.Comment{Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, Commits: refs}}
}

func demoTask() *taskmodel.Task {
	return &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "alice", Key: "DEMO-1", ProjectID: bson.NewObjectID()}
}

func TestNothingIsReviewedByDefault(t *testing.T) {
	w := &world{repos: []string{"acme/shop"}, report: handOver(taskmodel.CommitRef{SHA: shaA})}
	got, err := w.planner().Plan(t.Context(), demoTask(), "alice", nil, true)
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Empty(t, w.asked, "GitHub is not even asked")
}

func TestEveryHandOverGetsOneReviewPerCommit(t *testing.T) {
	w := &world{
		every: true, repos: []string{"acme/shop"},
		commits: map[string][]Commit{"acme/shop": {{SHA: shaA, At: noon.Add(time.Hour)}, {SHA: shaB, At: noon}}},
		report:  handOver(taskmodel.CommitRef{SHA: shaA}, taskmodel.CommitRef{SHA: shaB}),
		record:  &deliverymodel.Delivery{Commits: []deliverymodel.Commit{{Repo: "Acme/Shop", SHA: shaA}, {Repo: "Acme/Shop", SHA: shaB}}},
	}
	task := demoTask()
	for range 2 {
		got, err := w.planner().Plan(t.Context(), task, "alice", nil, true)
		require.NoError(t, err)
		require.Len(t, got, 1)
	}
	require.Len(t, w.stored, 1)
	r := w.stored[0]
	assert.Equal(t, shaA, r.SHA, "the newest commit, whatever the order in the report")
	assert.Equal(t, []string{shaB, shaA}, r.Commits)
	assert.Equal(t, "alice", r.OwnerID)
	assert.Equal(t, SourceProject, r.Source)
	assert.True(t, r.HoldsMerge() && r.HoldsClose())
}

func TestTheTierAndTheProjectShareOneCheck(t *testing.T) {
	w := &world{
		every: true, gates: true, repos: []string{"acme/shop"},
		reactions: []tasktier.Reaction{
			{Review: tasktier.ReviewCheck, Holds: tasktier.HoldsNone}, {Review: tasktier.ReviewSecurity, Holds: tasktier.HoldsMerge},
			{Review: tasktier.ReviewCodex, Holds: tasktier.HoldsMerge},
		},
		commits: map[string][]Commit{"acme/shop": {{SHA: shaA}}},
		report:  handOver(taskmodel.CommitRef{SHA: shaA}),
	}
	_, err := w.planner().Plan(t.Context(), demoTask(), "alice", nil, true)
	require.NoError(t, err)
	require.Len(t, w.stored, 3)
	assert.Equal(t, tasktier.ReviewCodex, w.stored[2].Review)
	assert.Equal(t, tasktier.HoldsMerge, w.stored[2].Holds)
	assert.Equal(t, tasktier.HoldsBoth, w.stored[0].Holds)
	assert.Equal(t, tasktier.ReviewSecurity, w.stored[1].Review)
	assert.Equal(t, tasktier.HoldsMerge, w.stored[1].Holds)
}

func TestATierHoldsNothingWithTheGatesOff(t *testing.T) {
	w := &world{
		repos:     []string{"acme/shop"},
		reactions: []tasktier.Reaction{{Review: tasktier.ReviewSecurity, Holds: tasktier.HoldsBoth}},
		commits:   map[string][]Commit{"acme/shop": {{SHA: shaA}}},
		report:    handOver(taskmodel.CommitRef{SHA: shaA}),
	}
	_, err := w.planner().Plan(t.Context(), demoTask(), "alice", nil, true)
	require.NoError(t, err)
	require.Len(t, w.stored, 1)
	assert.Equal(t, tasktier.HoldsNone, w.stored[0].Holds)
}

func TestACommitIsLookedForOnlyInTheProjectsRepos(t *testing.T) {
	w := &world{
		every: true, repos: []string{"acme/shop", "acme/site"},
		commits: map[string][]Commit{"acme/site": {{SHA: shaA}}, "other/private": {{SHA: shaB}}},
		report:  handOver(taskmodel.CommitRef{SHA: shaA, URL: "https://github.com/acme/site/commit/" + shaA}),
	}
	_, err := w.planner().Plan(t.Context(), demoTask(), "alice", nil, true)
	require.NoError(t, err)
	assert.Equal(t, []string{"acme/site"}, w.asked, "the repo of the link is asked first")

	w.report = handOver(taskmodel.CommitRef{SHA: shaB, URL: "https://github.com/other/private/commit/" + shaB})
	_, err = w.planner().Plan(t.Context(), demoTask(), "alice", nil, true)
	require.ErrorIs(t, err, ErrNoCommit)
	assert.NotContains(t, w.asked, "other/private")
}

func TestAPushAfterTheReportIsReviewed(t *testing.T) {
	w := &world{
		every: true, repos: []string{"acme/shop"}, report: handOver(taskmodel.CommitRef{SHA: shaA}),
		commits: map[string][]Commit{"acme/shop": {{SHA: shaA, At: noon}, {SHA: shaB, At: noon.Add(time.Minute)}}},
		record:  &deliverymodel.Delivery{PRs: []deliverymodel.PR{openPR(1, shaB)}},
	}
	got, err := w.planner().Plan(t.Context(), demoTask(), "alice", &Head{Repo: "Acme/Shop", SHA: shaB}, true)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, shaB, got[0].SHA)
}

func TestTheProjectsReviewDoesNotWaitForTheTier(t *testing.T) {
	w := &world{
		every: true, pending: true, repos: []string{"acme/shop"}, report: handOver(taskmodel.CommitRef{SHA: shaA}),
		commits: map[string][]Commit{"acme/shop": {{SHA: shaA}}},
	}
	got, err := w.planner().Plan(t.Context(), demoTask(), "alice", nil, true)
	require.ErrorIs(t, err, ErrTierPending)
	assert.Len(t, got, 1)
}
