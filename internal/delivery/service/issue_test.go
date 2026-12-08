package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/delivery"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/tenant"
)

// recInbox records captures per tenant.
type recInbox struct{ items map[string][]string }

func (r *recInbox) Capture(ctx context.Context, content string, _ thoughtmodel.ThoughtSource) (*thoughtmodel.Thought, error) {
	r.items[tenant.MustGet(ctx)] = append(r.items[tenant.MustGet(ctx)], content)
	return &thoughtmodel.Thought{}, nil
}

func TestService_Issue_OpenedGoesToInboxOncePerOwningTenant(t *testing.T) {
	inbox := &recInbox{items: map[string][]string{}}
	remote := "github.com/tggo/iamhero.dev"
	svc, err := New(Config{
		Storage: memStore{}, Logger: zap.NewNop(), Tasks: tasks{}, Inbox: inbox,
		Installs: installs{heroInstall: {"u1"}},
		Routes: routes{
			{TenantID: "u1", ProjectID: bson.NewObjectID(), ProjectKey: "HERO", Kind: eventmodel.RouteGitRemote, Pattern: remote},
			{TenantID: "u1", ProjectID: bson.NewObjectID(), ProjectKey: "OPS", Kind: eventmodel.RouteGitRemote, Pattern: remote},
			// another tenant lists the repo but does not own the installation
			{TenantID: "u2", ProjectID: bson.NewObjectID(), ProjectKey: "X", Kind: eventmodel.RouteGitRemote, Pattern: remote},
		},
	})
	require.NoError(t, err)
	ctx := context.Background()
	is := delivery.Issue{
		Installation: heroInstall, Action: "opened", Repo: "tggo/iamhero.dev", Number: 3,
		Title: "Crash on save", Body: "steps", URL: "https://github.com/tggo/iamhero.dev/issues/3", Author: "bob",
	}
	require.NoError(t, svc.Issue(ctx, is))

	require.Len(t, inbox.items["u1"], 1)
	assert.Equal(t, "Crash on save (tggo/iamhero.dev#3)\n\nhttps://github.com/tggo/iamhero.dev/issues/3 · by @bob\n\nsteps", inbox.items["u1"][0])
	assert.Empty(t, inbox.items["u2"], "a git_remote rule alone does not own the repo")

	is.Action = "closed"
	require.NoError(t, svc.Issue(ctx, is))
	assert.Len(t, inbox.items["u1"], 1, "only opened issues are captured")
}
