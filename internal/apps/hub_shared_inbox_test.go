package apps

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/apps/mocks"
)

// A member's GitHub tick for a repo goes with it when the repo leaves a project,
// so nobody can bring the sharing back by adding the repo again. What a shared
// inbox takes is checked in the delivery and ghinstall packages.
func TestHookRepoChange_TheTickLeavesWithTheRepo(t *testing.T) {
	routes, ticks := mocks.NewRepoRoutes(t), mocks.NewTickedRepos(t)
	var leaves func(context.Context, bson.ObjectID, string) error
	routes.EXPECT().OnRepoLeaves(mock.Anything).Run(func(f func(context.Context, bson.ObjectID, string) error) { leaves = f }).Once()
	hookRepoChange(routes, ticks, nil, nil, &config.Config{}, zap.NewNop())

	id := bson.NewObjectID()
	ticks.EXPECT().RepoLeaves(t.Context(), id, "github.com/acme/portal").Return(nil).Once()
	require.NoError(t, leaves(t.Context(), id, "github.com/acme/portal"))
}
