package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	agentmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// createOnlyStore is a RunStorage that keeps what Create is given; the
// queueing rule calls nothing else (a call to another method panics on the
// nil embedded interface, which would show a rule that grew).
type createOnlyStore struct {
	runner.RunStorage
	created []*model.Run
}

func (s *createOnlyStore) Create(_ context.Context, r *model.Run) error {
	r.ID = bson.NewObjectID()
	s.created = append(s.created, r)
	return nil
}

type oneTask struct{ t *taskmodel.Task }

func (o oneTask) GetByID(context.Context, string) (*taskmodel.Task, error) { return o.t, nil }

type availableYes struct{}

func (availableYes) Available(context.Context, *taskmodel.Task) (bool, error) { return true, nil }

type noopWorkflows struct{}

func (noopWorkflows) StartRun(context.Context, *model.Run) error { return nil }
func (noopWorkflows) Signal(context.Context, *model.Run) error   { return nil }

type fixedDefault struct {
	repo string
	err  error
}

func (f fixedDefault) DefaultRepo(context.Context, bson.ObjectID) (string, error) {
	return f.repo, f.err
}

func queueEnv(t *testing.T, tags []taskmodel.TagPair, def fixedDefault, projectRepos ...string) (*Runs, *createOnlyStore, *taskmodel.Task) {
	t.Helper()
	task := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "HERO-1", Tags: tags}
	store := &createOnlyStore{}
	s, err := NewRuns(RunConfig{Runs: store, Tasks: oneTask{task}, Available: availableYes{}, Workflows: noopWorkflows{}, Log: zap.NewNop()})
	require.NoError(t, err)
	rules := make([]agentmodel.Route, 0, len(projectRepos))
	for _, r := range projectRepos {
		rules = append(rules, agentmodel.Route{Kind: agentmodel.RouteGitRemote, Pattern: "github.com/" + r})
	}
	s.SetRepoRoutes(fakeRoutes{rules})
	s.SetRepoDefaults(def)
	return s, store, task
}

var agentTag = taskmodel.TagPair{Key: "agent"}

func TestRuns_Queue_DefaultRepo(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	tests := []struct {
		name         string
		tags         []taskmodel.TagPair
		def          fixedDefault
		projectRepos []string
		with         func(*model.Run)
		wantRepos    []string
		wantDefault  bool
		wantErr      string
	}{
		{name: "no repo tag and a default: the run gets the default", tags: []taskmodel.TagPair{agentTag}, def: fixedDefault{repo: "a/b"}, projectRepos: []string{"a/b"}, wantRepos: []string{"a/b"}, wantDefault: true},
		{name: "the task's repo tag wins over the default", tags: []taskmodel.TagPair{agentTag, {Key: "repo", Value: "c/d"}}, def: fixedDefault{repo: "a/b"}, projectRepos: []string{"a/b", "c/d"}, wantRepos: []string{"c/d"}},
		{name: "no default, one project repo: the run uses it (HERO-304)", tags: []taskmodel.TagPair{agentTag}, def: fixedDefault{}, projectRepos: []string{"a/b"}, wantRepos: []string{"a/b"}, wantDefault: true},
		{name: "no default, no project repos: scratch as before", tags: []taskmodel.TagPair{agentTag}, def: fixedDefault{}},
		{name: "no default, several project repos: refused", tags: []taskmodel.TagPair{agentTag}, def: fixedDefault{}, projectRepos: []string{"c/d", "a/b"}, wantErr: "several repos (a/b, c/d): choose repo:<owner/name>"},
		{name: "several project repos and a default: the default", tags: []taskmodel.TagPair{agentTag}, def: fixedDefault{repo: "c/d"}, projectRepos: []string{"a/b", "c/d"}, wantRepos: []string{"c/d"}, wantDefault: true},
		{name: "a resume stays where its session lives", tags: []taskmodel.TagPair{agentTag}, def: fixedDefault{repo: "a/b"}, projectRepos: []string{"a/b"}, with: func(r *model.Run) { r.ResumeSession = "7b0f3f0e-6f7e-4c3a-9d55-1b0e8f3a2c11" }},
		{name: "a take-over keeps the agent run's own repos", tags: []taskmodel.TagPair{agentTag}, def: fixedDefault{repo: "a/b"}, projectRepos: []string{"a/b"}, with: func(r *model.Run) { r.TakeOver, r.Repos = true, []string{"x/y"} }, wantRepos: []string{"x/y"}},
		{name: "default repo left the project: refused with the reason", tags: []taskmodel.TagPair{agentTag}, def: fixedDefault{repo: "a/b"}, projectRepos: []string{"c/d"}, wantErr: "default repo a/b is no longer a repo"},
		{name: "a database error is an error, not scratch", tags: []taskmodel.TagPair{agentTag}, def: fixedDefault{err: errors.New("mongo is down")}, wantErr: "mongo is down"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, store, task := queueEnv(t, tt.tags, tt.def, tt.projectRepos...)
			with := tt.with
			if with == nil {
				with = func(*model.Run) {}
			}
			r, err := s.queue(ctx, task.ID.Hex(), model.ModeAuto, with)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.Empty(t, store.created, "a refused run is not created")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.wantRepos, r.Repos)
			require.Equal(t, tt.wantDefault, r.RepoFromDefault)
			require.Equal(t, tt.wantRepos, store.created[0].Repos, "what was stored")
		})
	}
}

func TestRuns_Queue_DefaultRepoRefusalIsA422(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	s, _, task := queueEnv(t, []taskmodel.TagPair{agentTag}, fixedDefault{repo: "a/b"})
	_, err := s.queue(ctx, task.ID.Hex(), model.ModeAuto, func(*model.Run) {})
	require.Equal(t, 422, errx.HTTPStatus(err))
	require.True(t, isRefusal(err))
}

func TestRuns_Startable_RechecksTheDefaultRepoAtLease(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	s, _, task := queueEnv(t, []taskmodel.TagPair{agentTag}, fixedDefault{}, "a/b")
	queued := &model.Run{Repos: []string{"a/b"}, RepoFromDefault: true}
	require.NoError(t, s.startable(ctx, task, queued), "still a repo of the project")

	s.SetRepoRoutes(fakeRoutes{}) // remove_repo happened while the run waited
	err := s.startable(ctx, task, queued)
	require.Error(t, err)
	require.True(t, isRefusal(err), "the queued run is failed with the reason, not left waiting")
}
