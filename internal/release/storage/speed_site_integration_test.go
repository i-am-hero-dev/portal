//go:build integration

package storage_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/mocks"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/internal/release/refresh"
	refreshmocks "iamhero.dev/internal/release/refresh/mocks"
	"iamhero.dev/internal/release/service"
	servicemocks "iamhero.dev/internal/release/service/mocks"
	"iamhero.dev/internal/release/storage"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

func sha(letter string) string { return strings.Repeat(letter, 40) }

// speedSite is the release service and the reader of branches over the real storages,
// with GitHub and the projects as mocks.
type speedSite struct {
	t       *testing.T
	ctx     context.Context
	project bson.ObjectID
	cfg     *service.Config
	svc     *service.Service
	act     *refresh.Activity
	tasks   *taskstore.MongoStorage
	notes   *taskstore.CommentMongoStorage
	records *deliverystore.Mongo
	branch  release.Branch // main of acme/app: the commits after production "0"
}

func siteSchema(ses *mg.Session) error {
	ctx := context.Background()
	return errors.Join(storage.NewLines(ses).EnsureIndexes(ctx), storage.NewMarks(ses).EnsureIndexes(ctx), storage.NewSteps(ses).EnsureIndexes(ctx),
		taskstore.NewCommentMongoStorage(ses, zap.NewNop()).EnsureIndexes(ctx))
}

func newSpeedSite(t *testing.T, commits int) *speedSite {
	ses := dockermongo.DatabaseWith(t, siteSchema)
	log := zap.NewNop()
	s := &speedSite{
		t: t, ctx: tenant.Set(context.Background(), "alice"), project: bson.NewObjectID(),
		tasks: taskstore.NewMongoStorage(ses, log), notes: taskstore.NewCommentMongoStorage(ses, log), records: deliverystore.New(ses),
		branch: release.Branch{Name: "main", Known: true, Commits: make([]release.BranchCommit, 0, commits)},
	}
	uses := servicemocks.NewRepoUses(t)
	uses.EXPECT().ListTenant(mock.Anything).Return([]tasktier.RepoUse{{TenantID: "alice", ProjectID: s.project, Repo: "acme/app"}}, nil).Maybe()
	lines, steps := storage.NewLines(ses), storage.NewSteps(ses)
	s.cfg = &service.Config{
		Steps: steps, Lines: lines, All: lines, Marks: storage.NewMarks(ses), Tasks: s.tasks, Verdicts: s.notes,
		Deliveries: s.records, Logger: log, Uses: uses,
		Repos:   func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/app"}, nil },
		Refresh: func(context.Context, string) error { return nil },
	}
	var err error
	s.svc, err = service.New(s.cfg, "")
	require.NoError(t, err)
	projects := refreshmocks.NewProjects(t)
	projects.EXPECT().ProjectKey(mock.Anything, mock.Anything).Return("DEMO", nil).Maybe()
	s.act = &refresh.Activity{Lines: lines, All: lines, GitHub: s.github(), Projects: projects, Heads: s.svc, Log: log}
	return s
}

// github is a repo whose commits all passed their tests and change no file.
func (s *speedSite) github() *mocks.GitHub {
	gh, repo, any := mocks.NewGitHub(s.t), mocks.NewRepo(s.t), mock.Anything
	gh.EXPECT().Open(any, any, any, any).Return(repo, nil).Maybe()
	repo.EXPECT().Since(any, any, any).RunAndReturn(func(context.Context, string, int) (*release.Branch, error) {
		b := s.branch
		return &b, nil
	}).Maybe()
	repo.EXPECT().History(any, any, any).RunAndReturn(func(_ context.Context, commit string, _ int) ([]string, error) {
		return []string{commit}, nil
	}).Maybe()
	repo.EXPECT().Files(any, any).Return(nil, true, nil).Maybe()
	repo.EXPECT().ReadFile(any, any, any).Return(nil, false, nil).Maybe()
	repo.EXPECT().Checks(any, any).Return([]model.Check{{Name: "tests", Status: "completed", Conclusion: "success"}}, nil).Maybe()
	return gh
}

// add puts a commit on main.
func (s *speedSite) add(commit, title string) {
	parent := sha("0")
	if n := len(s.branch.Commits); n > 0 {
		parent = s.branch.Commits[n-1].SHA
	}
	s.branch.Commits = append(s.branch.Commits, release.BranchCommit{SHA: commit, Message: title, Parents: []string{parent}})
	s.branch.Head, s.branch.Total = commit, len(s.branch.Commits)
}

// deployed sends the marker of a release.
func (s *speedSite) deployed(repo, letter string) {
	n, err := s.svc.Deployed(s.ctx, repo, sha(letter))
	require.NoError(s.t, err)
	assert.Equal(s.t, 1, n)
}

// answer delivers the pushes and reads the branch.
func (s *speedSite) answer() {
	for i := range s.branch.Commits {
		s.svc.Pushed(context.Background(), "acme/app", s.branch.Commits[i].SHA)
	}
	require.NoError(s.t, s.act.Read(context.Background(), "acme/app"))
}
