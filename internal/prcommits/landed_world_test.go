package prcommits_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/service"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/prcommits"
	taskdomain "iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

func sha(c string) string { return strings.Repeat(c, 40) }

// records keeps each record as bytes, so nobody shares memory with it.
type records struct {
	delivery.Storage
	kept  map[bson.ObjectID][]byte
	asked func()                        // after WithCommits has read
	save  func(d *model.Delivery) error // before a save; nil = it works
}

func (r *records) Find(_ context.Context, id bson.ObjectID) (*model.Delivery, error) {
	raw, ok := r.kept[id]
	if !ok {
		return nil, delivery.ErrNotFound
	}
	var d model.Delivery
	return &d, bson.Unmarshal(raw, &d)
}

// DeployedRepos: the project deploys every repo of this world.
func (r *records) DeployedRepos(_ context.Context, _ bson.ObjectID, repos []string) ([]string, error) {
	return repos, nil
}

func (r *records) Save(_ context.Context, d *model.Delivery) error {
	if r.save != nil {
		if err := r.save(d); err != nil {
			return err
		}
	}
	if raw, ok := r.kept[d.TaskID]; ok {
		var have model.Delivery
		if err := bson.Unmarshal(raw, &have); err != nil {
			return err
		}
		if have.Version != d.Version {
			return delivery.ErrStale
		}
	}
	d.Version++
	raw, err := bson.Marshal(d)
	r.kept[d.TaskID] = raw
	return err
}

func (r *records) WithCommits(ctx context.Context, shas []string) ([]model.Delivery, error) {
	var out []model.Delivery
	for id := range r.kept {
		d, err := r.Find(ctx, id)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(shas, d.HasCommit) {
			out = append(out, *d)
		}
	}
	slices.SortFunc(out, func(a, b model.Delivery) int { return strings.Compare(a.TaskKey, b.TaskKey) })
	if asked := r.asked; asked != nil {
		r.asked = nil
		asked()
	}
	return out, nil
}

func (r *records) WithPR(ctx context.Context, projectID bson.ObjectID, number int) ([]model.Delivery, error) {
	var out []model.Delivery
	for id := range r.kept {
		d, err := r.Find(ctx, id)
		if err != nil {
			return nil, err
		}
		if d.ProjectID == projectID && slices.ContainsFunc(d.PRs, func(p model.PR) bool { return p.Number == number }) {
			out = append(out, *d)
		}
	}
	return out, nil
}

func (r *records) WithPRBranch(ctx context.Context, projectID bson.ObjectID, branch string) ([]model.Delivery, error) {
	var out []model.Delivery
	for id := range r.kept {
		d, err := r.Find(ctx, id)
		if err != nil {
			return nil, err
		}
		if d.ProjectID == projectID && slices.ContainsFunc(d.PRs, func(p model.PR) bool { return p.Branch == branch }) {
			out = append(out, *d)
		}
	}
	return out, nil
}

// lists has the commits that GitHub gives for a pull request, by number.
type lists map[int][]string

func (l lists) PRCommits(_ context.Context, _, _ string, number int) ([]prcommits.Commit, error) {
	var out []prcommits.Commit
	parent := "main"
	for _, s := range l[number] {
		out, parent = append(out, prcommits.Commit{SHA: s, Parents: []string{parent}}), s
	}
	return out, nil
}

func (lists) History(context.Context, string, string, string) ([]prcommits.Commit, error) {
	return nil, errors.New("not asked for")
}

type looks struct {
	asked []bson.ObjectID
	err   error
}

func (l *looks) Look(_ context.Context, id bson.ObjectID) error {
	l.asked = append(l.asked, id)
	return l.err
}

// world is one repo and the tasks DEMO-1 to DEMO-3. It has the real delivery service; the
// reads of commit lists wait in reads until they are run.
type world struct {
	t     *testing.T
	svc   *service.Service
	act   *prcommits.Activity
	recs  *records
	lists lists
	looks *looks
	proj  bson.ObjectID
	tasks map[string]bson.ObjectID
	now   time.Time
	reads []prcommits.Input
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, recs: &records{kept: map[bson.ObjectID][]byte{}}, lists: lists{}, looks: &looks{}, proj: bson.NewObjectID(), now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	w.tasks = map[string]bson.ObjectID{"DEMO-1": bson.NewObjectID(), "DEMO-2": bson.NewObjectID(), "DEMO-3": bson.NewObjectID()}
	w.act = &prcommits.Activity{GitHub: w.lists, Records: w.recs, Looks: w.looks}
	var err error
	w.svc, err = service.New(service.Config{Storage: w.recs, Routes: w, Tasks: w, Installs: w, Logger: zap.NewNop(), Clock: func() time.Time { return w.now }})
	require.NoError(t, err)
	w.svc.SetMergedCommits(w)
	return w
}

func (w *world) RoutesByRemote(context.Context, string) ([]eventmodel.Route, error) {
	return []eventmodel.Route{{TenantID: "u1", ProjectID: w.proj, ProjectKey: "DEMO", Kind: eventmodel.RouteGitRemote, Pattern: "github.com/acme/app"}}, nil
}

func (w *world) Tenants(context.Context, int64) ([]string, error) { return []string{"u1"}, nil }

func (w *world) SharesIssues(context.Context, int64, string, *ghinstall.Use) (bool, error) {
	return false, nil
}

func (w *world) FindByKey(_ context.Context, key string) (*taskmodel.Task, error) {
	id, ok := w.tasks[key]
	if !ok {
		return nil, taskdomain.ErrTaskNotFound
	}
	return &taskmodel.Task{ID: id, Key: key, ProjectID: w.proj}, nil
}

func (w *world) Read(_ context.Context, id bson.ObjectID, repo string, number int) error {
	w.reads = append(w.reads, prcommits.Input{TenantID: "u1", TaskID: id.Hex(), Repo: repo, PR: number})
	return nil
}

// merge tells of the merge of a task's pull request with these commits, a minute later.
func (w *world) merge(number int, key, base, merged string, commits ...string) {
	w.t.Helper()
	w.now = w.now.Add(time.Minute)
	w.lists[number] = commits
	require.NoError(w.t, w.svc.PullRequest(w.t.Context(), &delivery.PullRequest{
		Installation: 1, Repo: "acme/app", DefaultBranch: "main", BaseBranch: base, Number: number, Title: "feat: part " + fmt.Sprint(number), Action: "closed", State: "closed",
		Merged: true, HeadBranch: "hero/" + key, HeadSHA: commits[len(commits)-1], MergeSHA: merged,
	}))
}

// read runs the reads that wait.
func (w *world) read() {
	w.t.Helper()
	for _, in := range w.reads {
		require.NoError(w.t, w.act.Run(w.t.Context(), in))
	}
	w.reads = nil
}

func (w *world) deploy(shas ...string) []string {
	w.t.Helper()
	w.now = w.now.Add(time.Minute)
	res, err := w.svc.Deploy(tenant.Set(w.t.Context(), "u1"), delivery.Deploy{Env: model.EnvProduction, SHA: shas[0], Commits: shas[1:]})
	require.NoError(w.t, err)
	slices.Sort(res.Tasks)
	return res.Tasks
}

func (w *world) rollback(shas ...string) []string {
	w.t.Helper()
	res, err := w.svc.Rollback(tenant.Set(w.t.Context(), "u1"), delivery.Rollback{Env: model.EnvProduction, Commits: shas})
	require.NoError(w.t, err)
	return res.RolledBack
}

func (w *world) rec(key string) *model.Delivery {
	w.t.Helper()
	d, err := w.recs.Find(w.t.Context(), w.tasks[key])
	require.NoError(w.t, err)
	return d
}

func (r *records) WithMerge(ctx context.Context, sha string) ([]model.Delivery, error) {
	var out []model.Delivery
	for id := range r.kept {
		d, err := r.Find(ctx, id)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(d.PRs, func(p model.PR) bool { return p.MergeSHA == sha }) {
			out = append(out, *d)
		}
	}
	return out, nil
}
