package handlers_test

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	agentmodel "iamhero.dev/internal/agentevent/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/actor"
)

// The form asks only the member who connected GitHub, saves exactly the ticked
// repos, and an area-limited sign-in keeps the choice but cannot widen it.
func TestRunDefaults_FormLendsTickedRepos(t *testing.T) {
	proj := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}
	e, _, book, _ := defaultsEnv(t, "team", oneProject(t, proj), func(h *handlers.Handler, d *service.RunDefaults) {
		d.SetRepoRoutes(routeRules(t, "team", proj.ID,
			agentmodel.Route{Kind: agentmodel.RouteGitRemote, Pattern: "github.com/acme/app"},
			agentmodel.Route{Kind: agentmodel.RouteGitRemote, Pattern: "github.com/acme/payroll", AddedBy: "alice"},
			agentmodel.Route{Kind: agentmodel.RouteGitRemote, Pattern: "gitlab.com/acme/app", AddedBy: "alice"},
		))
		h.SetGitHubAccounts(func(ctx context.Context) ([]string, error) {
			if actor.Owner(ctx) == "alice" {
				return []string{"acme"}, nil
			}
			return nil, nil
		})
	})
	send := func(who, areas string, repos ...string) string {
		r := pageReq("/settings/runners/defaults", url.Values{"project": {"DEMO"}, "lend_repo": repos}, "team")
		r.Header.Set("X-Test-Person", who)
		r.Header.Set("X-Test-Areas", areas)
		_, page := e.do(t, r)
		return page
	}
	lent := func(repo string) bool {
		row := book.rows[proj.ID]
		return row != nil && slices.Contains(row.For("alice").LendRepos, repo)
	}

	get := formReq(http.MethodGet, "/settings/runners", nil, "team")
	get.Header.Set("X-Test-Person", "alice")
	_, page := e.do(t, get)
	require.Contains(t, page, `name="lend_repo" value="acme/app"`)
	require.Contains(t, page, "issues and PRs go to the inbox every member reads")
	require.Regexp(t, `(?s)value="acme/payroll".{0,300}you added it`, page)
	require.Equal(t, 1, strings.Count(page, "you added it:"), "not for the repo another member added")
	get.Header.Set("X-Test-Person", "bob")
	_, page = e.do(t, get)
	require.NotContains(t, page, `name="lend_repo"`)
	require.Contains(t, page, "must also have ticked the repo")

	require.Contains(t, send("alice", "", "acme/app"), "Run defaults saved.")
	require.True(t, lent("acme/app"))
	require.False(t, lent("acme/payroll"))
	require.Contains(t, send("alice", "Work", "acme/app", "acme/payroll"), "only a signed-in member without an area limit")
	require.False(t, lent("acme/payroll"))
	require.Contains(t, send("alice", "Work", "acme/app"), "Run defaults saved.")
	require.True(t, lent("acme/app"))
	send("alice", "")
	require.False(t, lent("acme/app"))
}
