package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// An agent cannot confirm a link, even one it added: that would let it open
// any vault file it links itself (HERO-274). The refusal comes before any
// storage call.
func TestConfirmLink_AgentIsRefused(t *testing.T) {
	ctx := actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "bot"})
	svc := &TaskService{}
	_, err := svc.ConfirmLink(ctx, "6b109731f372257159be9778", "vault:v/a.md")
	require.Error(t, err)
	assert.Equal(t, 403, errx.HTTPStatus(err), "got %v", err)

	// The system (a runner, a workflow) is not a person either (HERO-274 review).
	sys := actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "system", Type: actor.TypeSystem, Name: "runner"})
	_, err = svc.ConfirmLink(sys, "6b109731f372257159be9778", "vault:v/a.md")
	require.Error(t, err)
	assert.Equal(t, 403, errx.HTTPStatus(err), "got %v", err)
}
