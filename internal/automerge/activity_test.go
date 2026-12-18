package automerge

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// fakeRepo is GitHub for one PR: it counts merges and can be told to refuse.
type fakeRepo struct {
	pr       PRState
	checks   []Check
	merges   []string
	mergeErr error
}

func (r *fakeRepo) PullRequest(context.Context, int) (PRState, error) { return r.pr, nil }
func (r *fakeRepo) CheckRuns(context.Context, string) ([]Check, int, error) {
	return r.checks, len(r.checks), nil
}

func (r *fakeRepo) Merge(_ context.Context, _ int, sha, _ string) error {
	if r.mergeErr != nil {
		return r.mergeErr
	}
	r.merges = append(r.merges, sha)
	r.pr.Merged, r.pr.Open = true, false // GitHub now reports it merged
	return nil
}

type fakeGitHub struct {
	mu      sync.Mutex
	repo    *fakeRepo
	opened  int
	openErr error
}

func (g *fakeGitHub) Open(_ context.Context, _, _ string) (Repo, error) {
	g.mu.Lock()
	g.opened++
	g.mu.Unlock()
	if g.openErr != nil {
		return nil, g.openErr
	}
	return g.repo, nil
}

// fakeTasks keeps one task and what was done to it.
type fakeTasks struct {
	mu       sync.Mutex
	task     *taskmodel.Task
	comments []string
	failNext int // the next this many Comment calls fail
	moves    []string
}

func (f *fakeTasks) Get(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
	c := *f.task
	return &c, nil
}

func (f *fakeTasks) Comment(_ context.Context, _ bson.ObjectID, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNext > 0 {
		f.failNext--
		return errors.New("comment: 502")
	}
	f.comments = append(f.comments, body)
	return nil
}

func (f *fakeTasks) MoveStatus(_ context.Context, _ bson.ObjectID, status string) error {
	f.moves = append(f.moves, status)
	f.task.Status = status
	return nil
}

type fakeSettings struct{ on bool }

func (s fakeSettings) Enabled(context.Context, bson.ObjectID) (bool, error) { return s.on, nil }
func (s fakeSettings) Repos(context.Context, bson.ObjectID) ([]string, error) {
	return []string{"tggo/iamhero.dev"}, nil
}

func (s fakeSettings) RequiredChecks(context.Context, bson.ObjectID) ([]string, error) {
	return nil, nil
}

type fakeRuns struct{ prs []RunPR }

func (r fakeRuns) PRs(context.Context, bson.ObjectID) ([]RunPR, error) { return r.prs, nil }

// memRecords is delivery.Storage in memory, for one task.
type memRecords struct {
	mu       sync.Mutex
	rec      *model.Delivery
	failNext int // the next this many Save calls fail
}

func (m *memRecords) Find(context.Context, bson.ObjectID) (*model.Delivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rec == nil {
		return nil, delivery.ErrNotFound
	}
	c := *m.rec
	c.AutoMerges = append([]model.AutoMerge(nil), m.rec.AutoMerges...)
	return &c, nil
}

func (m *memRecords) Save(_ context.Context, d *model.Delivery) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failNext > 0 {
		m.failNext--
		return errors.New("save: down")
	}
	c := *d
	m.rec = &c
	return nil
}
func (m *memRecords) ByTasks(context.Context, []bson.ObjectID) ([]model.Delivery, error) {
	return nil, nil
}
func (m *memRecords) WithCommits(context.Context, []string) ([]model.Delivery, error) {
	return nil, nil
}
func (m *memRecords) Undeployed(context.Context, bson.ObjectID, string) ([]model.Delivery, error) {
	return nil, nil
}

// memSaid is Said in memory: a key is held until released.
type memSaid struct {
	mu   sync.Mutex
	held map[string]bool
}

func (m *memSaid) Reserve(_ context.Context, _ bson.ObjectID, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.held[key] {
		return false, nil
	}
	if m.held == nil {
		m.held = map[string]bool{}
	}
	m.held[key] = true
	return true, nil
}

func (m *memSaid) Release(_ context.Context, _ bson.ObjectID, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.held, key)
	return nil
}

// world is one agent PR ready to merge, and the activity over it.
type world struct {
	act   *Activity
	gh    *fakeGitHub
	tasks *fakeTasks
	recs  *memRecords
	in    Input
}

func newWorld(t *testing.T, status string) *world {
	t.Helper()
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-9", Title: "Do it", ProjectID: bson.NewObjectID(), Status: status}
	gh := &fakeGitHub{repo: &fakeRepo{pr: okPR(), checks: okChecks()}}
	recs := &memRecords{rec: &model.Delivery{
		TaskID: task.ID, TaskKey: task.Key, ProjectID: task.ProjectID,
		Branches: []model.Branch{{Repo: "tggo/iamhero.dev", Name: "hero/HERO-9", LastSHA: sha1}},
	}}
	w := &world{gh: gh, tasks: &fakeTasks{task: task}, recs: recs}
	w.act = &Activity{
		GitHub: gh, Tasks: w.tasks, Settings: fakeSettings{on: true}, Records: recs, Said: &memSaid{}, Log: zap.NewNop(),
		Runs: fakeRuns{prs: []RunPR{{Repo: "tggo/iamhero.dev", Number: 7, URL: "https://github.com/tggo/iamhero.dev/pull/7"}}},
	}
	w.in = Input{TenantID: "u1", TaskID: task.ID.Hex(), Repo: "tggo/iamhero.dev", PR: 7, SHA: sha1}
	return w
}

func (w *world) run(t *testing.T) Result {
	t.Helper()
	res, err := w.act.Run(context.Background(), w.in)
	require.NoError(t, err)
	return res
}

func TestActivity_MergesOnceAndIsIdempotentOnRedelivery(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	res := w.run(t)
	assert.Equal(t, ActionMerge, res.Action)
	assert.Equal(t, []string{sha1}, w.gh.repo.merges, "merged the judged head")
	assert.Equal(t, []string{"auto-merged PR #7 after 2 checks passed"}, w.tasks.comments)
	assert.Equal(t, []string{taskmodel.StatusReview}, w.tasks.moves, "to review, never done")
	e := w.recs.rec.FindAutoMerge("tggo/iamhero.dev", 7, sha1)
	require.NotNil(t, e)
	assert.Equal(t, model.AutoMergeMerged, e.Outcome)

	// The webhook is redelivered, and a retried activity runs again: the PR is
	// already merged, so nothing is called and nothing is said twice.
	w.run(t)
	w.gh.repo.pr = okPR() // even if GitHub still showed it open, our record stops a second merge
	w.run(t)
	assert.Len(t, w.gh.repo.merges, 1)
	assert.Len(t, w.tasks.comments, 1)
}

func TestActivity_SettingOffTouchesNothing(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	w.act.Settings = fakeSettings{on: false}
	res := w.run(t)
	assert.Equal(t, ActionIgnore, res.Action)
	assert.Zero(t, w.gh.opened, "no token minted for a project that did not opt in")
	assert.Empty(t, w.tasks.comments)
}

func TestActivity_PRNotFromARunIsNeverMerged(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.act.Runs = fakeRuns{}
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action)
	assert.Empty(t, w.gh.repo.merges)
	assert.Zero(t, w.gh.opened)
	assert.Equal(t, []string{"PR #7 not merged: PR #7 was not opened by a run of this project"}, w.tasks.comments)
}

func TestActivity_FailedCheckMovesReviewBackOnceAndNamesTheCheck(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.gh.repo.checks = append(okChecks(), Check{Name: "e2e", Status: "completed", Conclusion: "failure"})
	res := w.run(t)
	assert.Equal(t, ActionFail, res.Action)
	assert.Empty(t, w.gh.repo.merges)
	assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "check e2e failure")

	w.run(t) // another check run of the same head reaches the same verdict
	assert.Len(t, w.tasks.comments, 1, "once per sha")
	assert.Len(t, w.tasks.moves, 1)
}

func TestActivity_FailedCheckLeavesATaskNotInReviewWhereItIs(t *testing.T) {
	w := newWorld(t, taskmodel.StatusInProgress)
	w.gh.repo.checks = []Check{{Name: "e2e", Status: "completed", Conclusion: "failure"}}
	w.run(t)
	assert.Empty(t, w.tasks.moves)
	assert.Len(t, w.tasks.comments, 1)
}

func TestActivity_NotMergedIsSaidOncePerShaAndReason(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.gh.repo.pr.MergeableState = "dirty"
	w.run(t)
	w.run(t)
	require.Len(t, w.tasks.comments, 1)
	assert.Contains(t, w.tasks.comments[0], "not merged: the PR is not mergeable (GitHub says dirty)")

	w.gh.repo.pr.MergeableState = "blocked" // another reason for the same sha
	w.run(t)
	assert.Len(t, w.tasks.comments, 2)

	// After the owner fixes it, a later check run of the same head merges.
	w.gh.repo.pr.MergeableState = "clean"
	w.run(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.merges)
}
