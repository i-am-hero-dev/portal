package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// start_run is for the owner only: an agent inside a run must not start
// other agents, and an area-limited token is not the owner's full access.
func TestRequireOwnerToken(t *testing.T) {
	exp := utc.Now().Add(time.Hour)
	bg := context.Background()
	cases := map[string]struct {
		ctx    context.Context
		status int
	}{
		"browser session":            {bg, 0},
		"personal token":             {tokenhandlers.WithToken(bg, &model.Token{Name: "laptop"}), 0},
		"run token":                  {tokenhandlers.WithToken(bg, &model.Token{RunID: "r1", TaskKey: "HERO-1", ExpiresAt: &exp}), 403},
		"name Assistant, no purpose": {tokenhandlers.WithToken(bg, &model.Token{Name: "Assistant", ActorType: "agent"}), 0},
		"assistant by purpose":       {tokenhandlers.WithToken(bg, &model.Token{Name: "x", Purpose: "assistant", ActorType: "agent"}), 403},
		"agent token, own name":      {tokenhandlers.WithToken(bg, &model.Token{Name: "Claude Code", ActorType: "agent"}), 0},
		"area-limited":               {areascope.With(tokenhandlers.WithToken(bg, &model.Token{Name: "work"}), &areascope.Scope{Areas: []string{"Work"}}), 403},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := requireOwnerToken(tc.ctx)
			if tc.status == 0 {
				require.NoError(t, err)
				return
			}
			require.Equal(t, tc.status, errx.HTTPStatus(err))
		})
	}
	// The run gate refuses start_run for a run token on its own task too.
	ctxRun := tokenhandlers.WithToken(bg, &model.Token{RunID: "r1", TaskKey: "HERO-1", ExpiresAt: &exp})
	require.Error(t, runGate(ctxRun, "start_run", map[string]any{"task_key": "HERO-1"}, fakeParents))
}

// TestValidTemplate_ImageAndHosts: a verify template's image cannot look like
// a CLI option and its hosts cannot be local or internal names (HERO-327).
func TestValidTemplate_ImageAndHosts(t *testing.T) {
	ok := SetVerifyTemplateIn{Name: "go", Image: "golang:1.26", Commands: []string{"go test ./..."}}
	require.NoError(t, validTemplate(&ok))
	for _, img := range []string{"--privileged", "-v", " alpine", "a b", ""} {
		in := ok
		in.Image = img
		require.Error(t, validTemplate(&in), img)
	}
	for _, h := range []string{"printer.local", "db.internal:5432", "*.corp.internal", "x.localhost"} {
		in := ok
		in.Hosts = []string{h}
		require.Error(t, validTemplate(&in), h)
	}
	in := ok
	in.Hosts = []string{"*.atlassian.net"}
	require.NoError(t, validTemplate(&in))
}
