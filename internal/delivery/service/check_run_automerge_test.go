package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// autoMergeSpy remembers the requests it was given.
type autoMergeSpy struct {
	reqs []delivery.AutoMergeRequest
	err  error
}

func (s *autoMergeSpy) Trigger(_ context.Context, r delivery.AutoMergeRequest) error {
	s.reqs = append(s.reqs, r)
	return s.err
}

func (s *autoMergeSpy) Again(ctx context.Context, r delivery.AutoMergeRequest) error {
	return s.Trigger(ctx, r)
}

// HERO-171: a check run starts the auto-merge flow only for the head of an
// open agent PR (branch hero/<KEY>) of the task that holds the commit.
func TestService_CheckRun_StartsAutoMergeOnlyForAnOpenAgentPR(t *testing.T) {
	proj := bson.NewObjectID()
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1", ProjectID: proj}
	store, spy := memStore{}, &autoMergeSpy{}
	svc, err := New(Config{
		Storage: store, Logger: zap.NewNop(), Installs: installs{heroInstall: {"u1"}},
		Routes: routes{{TenantID: "u1", ProjectID: proj, ProjectKey: "HERO", Kind: eventmodel.RouteGitRemote, Pattern: "github.com/alice/portal"}},
		Tasks:  tasks{"u1/HERO-1": task},
	})
	require.NoError(t, err)
	svc.SetAutoMerge(spy)
	ctx := context.Background()
	save := func(prs ...model.PR) {
		d := &model.Delivery{TaskID: task.ID, TaskKey: "HERO-1", ProjectID: proj, Commits: []model.Commit{{Repo: "alice/portal", SHA: ciSHA}}, PRs: prs}
		require.NoError(t, store.Save(tenant.Set(ctx, "u1"), d))
	}
	run := delivery.CheckRun{Installation: heroInstall, Repo: "alice/portal", Name: "test", SHA: ciSHA, Conclusion: "success"}

	save(model.PR{Repo: "alice/portal", Number: 7, State: model.PROpen, Branch: "hero/HERO-1"})
	require.NoError(t, svc.CheckRun(ctx, run))
	require.Len(t, spy.reqs, 1)
	assert.Equal(t, delivery.AutoMergeRequest{TenantID: "u1", ProjectID: proj, TaskID: task.ID, TaskKey: "HERO-1", Repo: "alice/portal", PR: 7, SHA: ciSHA}, spy.reqs[0])

	// A hand-made PR, a closed one, a merged one, and a PR of another repo start nothing.
	spy.reqs = nil
	save(model.PR{Repo: "alice/portal", Number: 8, State: model.PROpen, Branch: "feature/x"},
		model.PR{Repo: "alice/portal", Number: 9, State: model.PRClosed, Branch: "hero/HERO-1"},
		model.PR{Repo: "alice/portal", Number: 10, State: model.PRMerged, Branch: "hero/HERO-1"},
		model.PR{Repo: "alice/other", Number: 11, State: model.PROpen, Branch: "hero/HERO-1"})
	require.NoError(t, svc.CheckRun(ctx, run))
	assert.Empty(t, spy.reqs)

	// A trigger that cannot start never fails the webhook: the check run is recorded.
	save(model.PR{Repo: "alice/portal", Number: 7, State: model.PROpen, Branch: "hero/HERO-1"})
	spy.err = errors.New("temporal is down")
	require.NoError(t, svc.CheckRun(ctx, run))
	assert.Len(t, spy.reqs, 1)
}
