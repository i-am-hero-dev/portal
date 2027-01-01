package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

// The MCP handler runs on a new context; an area-limited token must keep
// its scope there, or it would see every area.
func TestCarryAuth_KeepsAreaScope(t *testing.T) {
	sc := &areascope.Scope{Areas: []string{"Work"}}
	src := areascope.With(tenant.Set(context.Background(), "u1"), sc)

	dst := carryAuth(context.Background(), src)

	assert.Same(t, sc, areascope.From(dst))
	assert.Equal(t, "u1", tenant.Get(dst))
	assert.Nil(t, areascope.From(carryAuth(context.Background(), tenant.Set(context.Background(), "u1"))))
}

// The maker of the key reaches the tools: personal things are looked up by it.
func TestCarryAuth_KeepsTheKeysOwner(t *testing.T) {
	src := actor.WithOwner(tenant.Set(context.Background(), "team"), "bob")
	assert.Equal(t, "bob", actor.Owner(carryAuth(context.Background(), src)))
	assert.Empty(t, actor.Owner(carryAuth(context.Background(), tenant.Set(context.Background(), "u1"))))
}

// An agent stays an agent: what it sets is told from what a person set.
func TestCarryAuth_KeepsTheActorType(t *testing.T) {
	agent := actor.Actor{ID: "tok#7-100-5", Type: actor.TypeAgent, Name: "worker"}
	src := actor.Set(tenant.Set(context.Background(), "u1"), agent)
	assert.Equal(t, agent, actor.FromContext(carryAuth(context.Background(), src), "u1"))
}
