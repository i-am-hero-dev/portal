package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// HERO-286 review: only the owner is "you" in tag history (the template:
// tag trusts it); agents and system actors are named.
func TestActorName(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	assert.Equal(t, "you", actorName(ctx))
	assert.Equal(t, "you", actorName(actor.Set(ctx, actor.Actor{ID: "u1", Type: actor.TypeUser, Name: "Alex"})))
	assert.Equal(t, "MCP · Claude", actorName(actor.Set(ctx, actor.Actor{ID: "t", Type: actor.TypeAgent, Name: "MCP · Claude"})))
	assert.Equal(t, "agent", actorName(actor.Set(ctx, actor.Actor{ID: "t", Type: actor.TypeAgent})))
	assert.Equal(t, "github", actorName(actor.Set(ctx, actor.Actor{ID: "gh", Type: actor.TypeSystem, Name: "github"})))
	assert.Equal(t, "system", actorName(actor.Set(ctx, actor.Actor{ID: "x", Type: actor.TypeSystem})))
}
