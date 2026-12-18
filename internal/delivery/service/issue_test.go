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

func TestService_Issue_OpenedGoesToInboxOncePerInstallationTenant(t *testing.T) {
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
	assert.Len(t, inbox.items["u1"], 1, "two projects listing the repo still give one item")

	is.Action = "closed"
	require.NoError(t, svc.Issue(ctx, is))
	assert.Len(t, inbox.items["u1"], 1, "only opened issues are captured")
}

// newInboxSvc is a service whose installation belongs to u1 and where no
// project lists any repo.
func newInboxSvc(t *testing.T) (*Service, *recInbox) {
	t.Helper()
	inbox := &recInbox{items: map[string][]string{}}
	svc, err := New(Config{
		Storage: memStore{}, Logger: zap.NewNop(), Tasks: tasks{}, Inbox: inbox, Routes: routes{},
		Installs: installs{heroInstall: {"u1"}},
	})
	require.NoError(t, err)
	return svc, inbox
}

func TestService_Issue_RepoWithoutProjectStillGoesToInbox(t *testing.T) {
	svc, inbox := newInboxSvc(t)
	require.NoError(t, svc.Issue(context.Background(), delivery.Issue{
		Installation: heroInstall, Action: "opened", Repo: "tggo/goRDFlib", Number: 7,
		Title: "Parser bug", URL: "https://github.com/tggo/goRDFlib/issues/7", Author: "alice",
	}))
	require.Len(t, inbox.items["u1"], 1)
	assert.Equal(t, "Parser bug (tggo/goRDFlib#7)\n\nhttps://github.com/tggo/goRDFlib/issues/7 · by @alice", inbox.items["u1"][0])
}

func TestService_PullRequest_OnlyOpenedGoesToInbox(t *testing.T) {
	svc, inbox := newInboxSvc(t)
	ctx := context.Background()
	pr := delivery.PullRequest{
		Installation: heroInstall, Repo: "tggo/goRDFlib", Number: 9, Title: "Fix turtle escape",
		Body: "details", URL: "https://github.com/tggo/goRDFlib/pull/9", Author: "alice", State: "open",
	}
	for _, action := range []string{"synchronize", "edited", "closed", "reopened"} {
		pr.Action = action
		require.NoError(t, svc.PullRequest(ctx, &pr))
	}
	assert.Empty(t, inbox.items["u1"])

	pr.Action = "opened"
	require.NoError(t, svc.PullRequest(ctx, &pr))
	require.Len(t, inbox.items["u1"], 1)
	assert.Equal(t, "PR: Fix turtle escape (tggo/goRDFlib#9)\n\nhttps://github.com/tggo/goRDFlib/pull/9 · by @alice\n\ndetails", inbox.items["u1"][0])
}

func TestService_Inbox_SkipsOwnAndBotItems(t *testing.T) {
	tests := []struct {
		name, repo, author string
		want               int
	}{
		{"repo owner", "tggo/goRDFlib", "tggo", 0},
		{"repo owner other case", "tggo/goRDFlib", "TGGO", 0},
		{"bot", "tggo/goRDFlib", "dependabot[bot]", 0},
		{"person into an org repo", "acme/portal", "tggo", 1},
		{"outside author", "tggo/goRDFlib", "alice", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, inbox := newInboxSvc(t)
			ctx := context.Background()
			require.NoError(t, svc.PullRequest(ctx, &delivery.PullRequest{Installation: heroInstall, Action: "opened", Repo: tt.repo, Number: 1, Author: tt.author}))
			require.NoError(t, svc.Issue(ctx, delivery.Issue{Installation: heroInstall, Action: "opened", Repo: tt.repo, Number: 2, Author: tt.author}))
			assert.Len(t, inbox.items["u1"], 2*tt.want)
		})
	}
}

func TestService_Inbox_UnboundInstallationAddsNothing(t *testing.T) {
	svc, inbox := newInboxSvc(t)
	require.NoError(t, svc.Issue(context.Background(), delivery.Issue{Installation: 999, Action: "opened", Repo: "x/y", Number: 1, Author: "alice"}))
	assert.Empty(t, inbox.items)
}
