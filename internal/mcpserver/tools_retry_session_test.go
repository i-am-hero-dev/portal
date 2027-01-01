package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// An agent must not continue a session, its own included.
func TestRetrySession_OwnerOnly(t *testing.T) {
	bg, exp := context.Background(), utc.Now()
	write := []string{model.ScopeTasksWrite}
	s := &Server{}
	for name, ctx := range map[string]context.Context{
		"run token":    tokenhandlers.WithToken(bg, &model.Token{RunID: "r1", TaskKey: "DEMO-1", ExpiresAt: &exp, Scopes: write}),
		"assistant":    tokenhandlers.WithToken(bg, &model.Token{Purpose: "assistant", Scopes: write}),
		"area-limited": areascope.With(tokenhandlers.WithToken(bg, &model.Token{Name: "work", Scopes: write}), &areascope.Scope{Areas: []string{"Work"}}),
		"read only":    tokenhandlers.WithToken(bg, &model.Token{Name: "laptop", Scopes: []string{model.ScopeTasksRead}}),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := s.retrySession(ctx, nil, RetrySessionIn{TaskKey: "DEMO-1"})
			require.Equal(t, 403, errx.HTTPStatus(err), "%v", err)
		})
	}
	run := tokenhandlers.WithToken(bg, &model.Token{RunID: "r1", TaskKey: "DEMO-1", ExpiresAt: &exp})
	require.Error(t, runGate(run, "retry_session", map[string]any{"task_key": "DEMO-1"}, fakeParents))
}
