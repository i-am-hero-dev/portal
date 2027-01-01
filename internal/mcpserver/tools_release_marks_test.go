package mcpserver

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// Clearing a hold, approving and naming the checks let code out, so only a
// token with releases:write and no area limit does them; a hold only stops it.
func TestReleaseMarks_WhoMay(t *testing.T) {
	s := &Server{}
	write := &model.Token{Name: "work", Scopes: []string{model.ScopeTasksWrite}}
	release := &model.Token{Name: "deploy", Scopes: []string{model.ScopeTasksWrite, model.ScopeReleasesWrite}}
	computer := tokenhandlers.WithToken(context.Background(), write)
	area := areascope.With(tokenhandlers.WithToken(context.Background(), release), &areascope.Scope{Areas: []string{"Work"}})
	helper := tokenhandlers.WithToken(context.Background(), &model.Token{Purpose: "assistant", Scopes: release.Scopes})
	run := tokenhandlers.WithToken(context.Background(), &model.Token{RunID: "r1", Scopes: release.Scopes})
	called := func(bson.ObjectID) (*releasemodel.Mark, error) {
		t.Error("the change was made")
		return nil, errx.Validation("x")
	}
	for name, ctx := range map[string]context.Context{"computer": computer, "area": area, "assistant": helper, "run": run} {
		for _, action := range []string{"clear a hold or an approval", "approve a commit"} {
			_, _, err := s.markCommit(ctx, "DEMO", action, called)
			require.Error(t, err, name)
			assert.Equal(t, 403, errx.HTTPStatus(err), name)
			assert.Contains(t, err.Error(), action)
		}
		_, _, err := s.setReleaseChecks(ctx, nil, ReleaseChecksIn{ProjectKey: "DEMO"})
		require.Error(t, err)
		assert.Equal(t, 403, errx.HTTPStatus(err), name)
	}
	reader := tokenhandlers.WithToken(context.Background(), &model.Token{Scopes: []string{model.ScopeTasksRead}})
	_, _, err := s.markCommit(reader, "DEMO", "", called)
	assert.Equal(t, 403, errx.HTTPStatus(err), "a hold needs the write scope")
	require.NoError(t, requireReleaseToken(tokenhandlers.WithToken(context.Background(), release), "approve a commit"))
	require.NoError(t, requireReleaseToken(context.Background(), "approve a commit"), "a browser session")
}

// The registered tools themselves refuse a computer's token: the action each
// passes on is what turns the check on.
func TestReleaseTools_RefuseAnOrdinaryToken(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		scopes  []string
		refused bool
	}{
		{[]string{model.ScopeTasksRead, model.ScopeTasksWrite}, true},
		{[]string{model.ScopeTasksWrite, model.ScopeReleasesWrite}, false},
	} {
		srv := fullServer(t)
		srv.cfg.Projects = Listing(t)
		srv.mcp.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				return next(tokenhandlers.WithToken(ctx, &model.Token{Scopes: c.scopes}), method, req)
			}
		})
		ct, st := mcp.NewInMemoryTransports()
		ss, err := srv.mcp.Connect(t.Context(), st, nil)
		require.NoError(t, err)
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), ct, nil)
		require.NoError(t, err)
		for tool, args := range map[string]map[string]any{
			"approve_commit":     {"project_key": "NOPE", "sha": "a1b2c3d4", "reason": "x"},
			"clear_mark":         {"project_key": "NOPE", "mark_id": "m1"},
			"set_release_checks": {"project_key": "NOPE", "checks": []string{"tests"}},
			"hold_commit":        {"project_key": "NOPE", "sha": "a1b2c3d4", "reason": "x"},
		} {
			res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
			require.NoError(t, err, tool)
			text, err := json.Marshal(res.Content)
			require.NoError(t, err)
			if c.refused && tool != "hold_commit" {
				assert.Contains(t, string(text), "releases:write scope", tool)
			} else {
				assert.Contains(t, string(text), "project not found", tool)
			}
		}
		require.NoError(t, cs.Close())
		_ = ss.Wait()
	}
}
