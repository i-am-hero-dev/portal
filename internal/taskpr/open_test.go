package taskpr

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/prpolicy"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// opensAll is GitHub where a pull request can always be opened.
type opensAll struct {
	*fakeGitHub
	opened int
}

func (g *opensAll) Open(context.Context, *ghinstall.Use, string, *Draft) (Opened, error) {
	g.opened++
	return Opened{Number: 9}, nil
}

type noLinks struct{}

func (noLinks) AddLink(context.Context, string, taskmodel.Link) (*taskmodel.Task, error) {
	return &taskmodel.Task{}, nil
}

// The App can be back between the look at the rules and the opening. The pull request
// would be on record beside an old "asks for none", so nothing may be opened.
func TestOpen_NothingWhileTheAppIsNotConnected(t *testing.T) {
	const repo = "acme/app"
	gh := &opensAll{fakeGitHub: &fakeGitHub{rules: map[string]prpolicy.Policy{repo: {Required: true}}, rulesErr: ErrNotConnected}}
	stored := asked{repo: false}
	s := &Service{GitHub: gh, Policies: stored, Links: noLinks{}, Log: zap.NewNop(),
		Records: oneRecord{rec: &model.Delivery{Opened: []model.OpenedPR{{Repo: repo, Number: 9}}}}, Runs: runPRs{},
		Repos: func(context.Context, bson.ObjectID) ([]string, error) { return []string{repo}, nil }}
	ctx, task := tenant.Set(t.Context(), "u1"), &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}

	_, err := s.Open(ctx, task, repo)
	require.ErrorContains(t, err, "is not connected to it")
	require.ErrorContains(t, err, "call open_pr again")
	assert.Zero(t, gh.opened)

	gh.rulesErr = nil // connected again: the same call opens it, and what the repo asks for is known
	_, err = s.Open(ctx, task, repo)
	require.NoError(t, err)
	assert.Equal(t, 1, gh.opened)
	assert.Equal(t, asked{repo: true}, stored)
}
