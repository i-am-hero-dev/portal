package tierdiff

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

type fakeRepo struct {
	pulls   map[int]Pull
	commits map[string]Commit
	err     error
}

func (r *fakeRepo) Pull(_ context.Context, n int) (Pull, error) {
	if r.err != nil {
		return Pull{}, r.err
	}
	return r.pulls[n], nil
}

func (r *fakeRepo) Commit(_ context.Context, sha string) (Commit, error) {
	if r.err != nil {
		return Commit{}, r.err
	}
	return r.commits[sha], nil
}

type fakeGitHub struct {
	repos map[string]*fakeRepo
}

func (g fakeGitHub) Open(_ context.Context, _, repo string) (Repo, error) {
	r, ok := g.repos[repo]
	if !ok {
		return nil, ErrNoAccess
	}
	return r, nil
}

type fakeTasks struct{ t *taskmodel.Task }

func (f fakeTasks) Get(context.Context, bson.ObjectID) (*taskmodel.Task, error) { return f.t, nil }

type fakeRuns struct{ prs []RunPR }

func (f fakeRuns) PRs(context.Context, bson.ObjectID) ([]RunPR, error) { return f.prs, nil }

type memRecords struct {
	delivery.Storage
	rec *model.Delivery
}

func (m memRecords) Find(context.Context, bson.ObjectID) (*model.Delivery, error) {
	if m.rec == nil {
		return nil, delivery.ErrNotFound
	}
	return m.rec, nil
}

type fakeTiers struct {
	applies  bool
	gatesOn  bool     // the project's tier gates switch
	gatesErr error    // reading the switch fails
	markErr  error    // MarkPending fails
	pending  []string // gens marked pending
	got      []tasktier.Diff
	gens     []string
	reasons  []string
	done     map[string]bool // a gen already recorded: a second record is a no-op
}

func (f *fakeTiers) Applies(context.Context, *taskmodel.Task) (bool, error) { return f.applies, nil }

func (f *fakeTiers) GatesOnForProject(context.Context, bson.ObjectID) (bool, error) {
	return f.gatesOn, f.gatesErr
}

func (f *fakeTiers) StagePending(_ context.Context, t *taskmodel.Task, gen string) error {
	if f.markErr != nil {
		return f.markErr
	}
	f.pending = append(f.pending, gen)
	t.Tier = &tasktier.Values{Actual: tasktier.Actual{State: tasktier.StatePending, Gen: gen}}
	return nil
}

func (f *fakeTiers) RecordDiff(_ context.Context, _ *taskmodel.Task, gen string, d tasktier.Diff, reason string) (bool, error) {
	if f.done == nil {
		f.done = map[string]bool{}
	}
	if f.done[gen] {
		return false, nil
	}
	f.done[gen] = true
	f.got = append(f.got, d)
	f.gens = append(f.gens, gen)
	f.reasons = append(f.reasons, reason)
	return true, nil
}

const (
	sha1 = "1111111111111111111111111111111111111111"
	sha2 = "2222222222222222222222222222222222222222"
)

var nextGen int

func run(t *testing.T, gh fakeGitHub, rec *model.Delivery, runs []RunPR, tiers *fakeTiers) error {
	t.Helper()
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-9"}
	a := &Activity{GitHub: gh, Tasks: fakeTasks{task}, Runs: fakeRuns{runs}, Records: memRecords{rec: rec}, Tiers: tiers, Log: zap.NewNop()}
	nextGen++
	return a.Run(context.Background(), Input{TenantID: "u1", TaskID: task.ID.Hex(), Gen: fmt.Sprintf("g%d", nextGen)})
}

func TestActivity_PRFilesAreRecorded(t *testing.T) {
	gh := fakeGitHub{repos: map[string]*fakeRepo{"o/a": {pulls: map[int]Pull{7: {Open: true, HeadSHA: sha1, Files: []string{"db/migrations/1.sql"}, Full: true}}}}}
	rec := &model.Delivery{PRs: []model.PR{{Repo: "o/a", Number: 7, State: "open"}}}
	tiers := &fakeTiers{applies: true}
	require.NoError(t, run(t, gh, rec, nil, tiers))
	require.Len(t, tiers.got, 1)
	assert.Equal(t, []string{"db/migrations/1.sql"}, tiers.got[0].Files)
	assert.Equal(t, []string{sha1}, tiers.got[0].SHAs)
	assert.Empty(t, tiers.got[0].Unavailable)
}

// A manual task has commits and no PR: they are read commit by commit.
func TestActivity_ManualCommitsAreRead(t *testing.T) {
	gh := fakeGitHub{repos: map[string]*fakeRepo{"o/a": {commits: map[string]Commit{sha1: {Files: []string{"a.go"}, Full: true}, sha2: {Files: []string{"b.go"}, Full: true}}}}}
	rec := &model.Delivery{Commits: []model.Commit{{Repo: "o/a", SHA: sha1}, {Repo: "o/a", SHA: sha2}}}
	tiers := &fakeTiers{applies: true}
	require.NoError(t, run(t, gh, rec, nil, tiers))
	assert.ElementsMatch(t, []string{"a.go", "b.go"}, tiers.got[0].Files)
	assert.Equal(t, []string{sha1, sha2}, tiers.got[0].SHAs)
}

func TestActivity_NoCodeIsNotApplicable(t *testing.T) {
	tiers := &fakeTiers{applies: true}
	require.NoError(t, run(t, fakeGitHub{}, nil, nil, tiers)) // no delivery record at all
	require.Len(t, tiers.got, 1)
	assert.True(t, tiers.got[0].NoCode)
}

func TestActivity_UnreadableForGoodIsUnavailableNotPartial(t *testing.T) {
	cases := map[string]struct {
		gh  fakeGitHub
		rec *model.Delivery
	}{
		"repo not accessible": {fakeGitHub{}, &model.Delivery{PRs: []model.PR{{Repo: "o/a", Number: 7, State: "open"}}}},
		"files cut": {
			fakeGitHub{repos: map[string]*fakeRepo{"o/a": {pulls: map[int]Pull{7: {Open: true, Files: []string{"a.go"}, Full: false}}}}},
			&model.Delivery{PRs: []model.PR{{Repo: "o/a", Number: 7, State: "open"}}},
		},
		"commit list cut": {
			fakeGitHub{repos: map[string]*fakeRepo{"o/a": {commits: map[string]Commit{sha1: {Files: []string{"a.go"}, Full: false}}}}},
			&model.Delivery{Commits: []model.Commit{{Repo: "o/a", SHA: sha1}}},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			tiers := &fakeTiers{applies: true}
			require.NoError(t, run(t, c.gh, c.rec, nil, tiers))
			require.Len(t, tiers.got, 1)
			assert.NotEmpty(t, tiers.got[0].Unavailable)
			assert.Empty(t, tiers.got[0].Files, "never a part of the diff")
		})
	}
}

// A GitHub error that may pass is returned, not recorded: Temporal retries it.
func TestActivity_TransientGitHubErrorIsRetried(t *testing.T) {
	gh := fakeGitHub{repos: map[string]*fakeRepo{"o/a": {err: errors.New("502")}}}
	rec := &model.Delivery{PRs: []model.PR{{Repo: "o/a", Number: 7, State: "open"}}}
	tiers := &fakeTiers{applies: true}
	require.Error(t, run(t, gh, rec, nil, tiers))
	assert.Empty(t, tiers.got, "nothing recorded yet")
}

// A commit no PR covers is read next to the PR: a templ-only PR and a separate
// commit with a migration is not "complete, nothing special".
func TestActivity_CommitNextToAPRIsRead(t *testing.T) {
	gh := fakeGitHub{repos: map[string]*fakeRepo{"o/a": {
		pulls:   map[int]Pull{7: {Open: true, HeadSHA: sha1, Files: []string{"v.templ"}, Full: true}},
		commits: map[string]Commit{sha2: {Files: []string{"db/migrations/1.sql"}, Full: true}},
	}}}
	rec := &model.Delivery{PRs: []model.PR{{Repo: "o/a", Number: 7, State: "open"}}, Commits: []model.Commit{{Repo: "o/a", SHA: sha2}}}
	tiers := &fakeTiers{applies: true}
	require.NoError(t, run(t, gh, rec, nil, tiers))
	assert.ElementsMatch(t, []string{"v.templ", "db/migrations/1.sql"}, tiers.got[0].Files)
}

// An abandoned PR does not hide the task's commits in the same repo.
func TestActivity_AbandonedPRDoesNotHideCommits(t *testing.T) {
	gh := fakeGitHub{repos: map[string]*fakeRepo{"o/a": {
		pulls:   map[int]Pull{7: {Open: false, Merged: false}},
		commits: map[string]Commit{sha2: {Files: []string{"db/migrations/1.sql"}, Full: true}},
	}}}
	rec := &model.Delivery{PRs: []model.PR{{Repo: "o/a", Number: 7, State: "closed"}}, Commits: []model.Commit{{Repo: "o/a", SHA: sha2}}}
	tiers := &fakeTiers{applies: true}
	require.NoError(t, run(t, gh, rec, nil, tiers))
	assert.Equal(t, []string{"db/migrations/1.sql"}, tiers.got[0].Files)
	assert.Equal(t, []string{sha2}, tiers.got[0].SHAs)
}

// The unavailable fallback and a late read of the same hand-over write once.
func TestActivity_RecordUnavailableIsBoundToTheHandOver(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-9"}
	tiers := &fakeTiers{applies: true}
	a := &Activity{GitHub: fakeGitHub{}, Tasks: fakeTasks{task}, Runs: fakeRuns{}, Records: memRecords{}, Tiers: tiers, Log: zap.NewNop()}
	in := Input{TenantID: "u1", TaskID: task.ID.Hex(), Gen: "g1"}
	require.NoError(t, a.RecordUnavailable(context.Background(), in, "GitHub down"))
	require.NoError(t, a.Run(context.Background(), in)) // a late read of the same hand-over
	require.Len(t, tiers.got, 1)
	assert.Equal(t, "GitHub down", tiers.got[0].Unavailable)
}

// Inputs with no tenant or no generation are refused before storage is touched
// (storage that needs a tenant panics without one), and are not retried.
func TestActivity_NoTenantOrGenIsRefused(t *testing.T) {
	a := &Activity{Log: zap.NewNop()}
	id := bson.NewObjectID().Hex()
	for _, in := range []Input{{TaskID: id, Gen: "g"}, {TenantID: "u1", TaskID: id}} {
		require.NotPanics(t, func() {
			err := a.Run(context.Background(), in)
			var app *temporal.ApplicationError
			require.ErrorAs(t, err, &app)
			assert.True(t, app.NonRetryable())
			require.Error(t, a.RecordUnavailable(context.Background(), in, "x"))
		})
	}
}

func TestActivity_BadInputIsNotRetried(t *testing.T) {
	a := &Activity{Log: zap.NewNop()}
	err := a.Run(context.Background(), Input{TenantID: "u1", TaskID: "x", Gen: "g"})
	require.Error(t, err)
	var app *temporal.ApplicationError
	require.ErrorAs(t, err, &app)
	assert.True(t, app.NonRetryable())
}

func TestActivity_AbandonedPRIsSkippedAndRunPRsAreAdded(t *testing.T) {
	gh := fakeGitHub{repos: map[string]*fakeRepo{
		"o/a": {pulls: map[int]Pull{1: {Open: false, Merged: false, Files: []string{"db/migrations/1.sql"}, Full: true}}},
		"o/b": {pulls: map[int]Pull{3: {Open: true, HeadSHA: sha2, Files: []string{"b.go"}, Full: true}}},
	}}
	rec := &model.Delivery{PRs: []model.PR{{Repo: "o/a", Number: 1, State: model.PRClosed}}}
	tiers := &fakeTiers{applies: true}
	require.NoError(t, run(t, gh, rec, []RunPR{{Repo: "o/b", Number: 3}}, tiers))
	assert.Equal(t, []string{"b.go"}, tiers.got[0].Files)
}

func TestActivity_TaskWithoutATierRecordsNothing(t *testing.T) {
	tiers := &fakeTiers{applies: false}
	require.NoError(t, run(t, fakeGitHub{}, nil, nil, tiers))
	assert.Empty(t, tiers.got)
}

// A hand-over after a send-back records again: nothing is deduplicated here.
func TestActivity_EveryHandOverRecords(t *testing.T) {
	tiers := &fakeTiers{applies: true}
	require.NoError(t, run(t, fakeGitHub{}, nil, nil, tiers))
	require.NoError(t, run(t, fakeGitHub{}, nil, nil, tiers))
	assert.Len(t, tiers.got, 2)
}

// The shas of the actual cover the PR heads and every separate commit read.
func TestActivity_ShasCoverPRHeadsAndCommits(t *testing.T) {
	gh := fakeGitHub{repos: map[string]*fakeRepo{"o/a": {
		pulls:   map[int]Pull{7: {Open: true, HeadSHA: sha1, Files: []string{"v.templ"}, Full: true}},
		commits: map[string]Commit{sha2: {Files: []string{"db/migrations/1.sql"}, Full: true}},
	}}}
	rec := &model.Delivery{PRs: []model.PR{{Repo: "o/a", Number: 7, State: "open"}}, Commits: []model.Commit{{Repo: "o/a", SHA: sha2}, {Repo: "o/a", SHA: sha2}}}
	tiers := &fakeTiers{applies: true}
	require.NoError(t, run(t, gh, rec, nil, tiers))
	assert.Equal(t, []string{sha1, sha2}, tiers.got[0].SHAs)
}

// The commits of a pull request that was read are not read again: its diff says
// what is left of them. Others next to it are.
func TestActivity_ReadsTheDiffOfThePROnly(t *testing.T) {
	const undone, mainMerged, manual, squash = "3333333333333333333333333333333333333333", "4444444444444444444444444444444444444444", "5555555555555555555555555555555555555555", "6666666666666666666666666666666666666666"
	files := func(name string) Commit { return Commit{Files: []string{name}, Full: true} }
	for state, want := range map[string][]string{model.PROpen: {"v.templ", "manual.go", "squash.go"}, model.PRMerged: {"v.templ", "manual.go"}} {
		gh := fakeGitHub{repos: map[string]*fakeRepo{"o/a": {
			pulls:   map[int]Pull{7: {Open: state == model.PROpen, Merged: state == model.PRMerged, HeadSHA: sha1, Files: []string{"v.templ"}, Full: true}},
			commits: map[string]Commit{undone: files("db/migrations/1.sql"), mainMerged: files("others.go"), sha1: files("v.templ"), manual: files("manual.go"), squash: files("squash.go")},
		}}}
		pr := model.PR{Repo: "O/a", Number: 7, State: state, HeadSHA: sha1}
		if state == model.PRMerged {
			pr.MergeSHA = squash
		}
		rec := &model.Delivery{PRs: []model.PR{pr}, Commits: []model.Commit{
			{Repo: "o/a", SHA: undone, Start: true}, {Repo: "o/a", SHA: mainMerged, Prev: undone}, {Repo: "o/a", SHA: sha1, Prev: mainMerged},
			{Repo: "o/a", SHA: manual, OnDefault: true}, {Repo: "o/a", SHA: squash, OnDefault: true},
		}}
		tiers := &fakeTiers{applies: true}
		require.NoError(t, run(t, gh, rec, nil, tiers))
		assert.Equal(t, want, tiers.got[0].Files, state)
	}
}
