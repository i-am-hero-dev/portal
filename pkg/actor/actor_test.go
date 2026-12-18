package actor_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/actor"
)

func TestFromContext(t *testing.T) {
	got := actor.FromContext(context.Background(), "u1")
	assert.Equal(t, actor.Actor{ID: "u1", Type: actor.TypeUser}, got)

	agent := actor.Actor{ID: "tok1", Type: actor.TypeAgent, Name: "planner"}
	got = actor.FromContext(actor.Set(context.Background(), agent), "u1")
	assert.Equal(t, agent, got)

	bad := actor.Set(context.Background(), actor.Actor{ID: "x", Type: "robot"})
	assert.Equal(t, actor.TypeUser, actor.FromContext(bad, "u1").Type)
}

func TestExplicit(t *testing.T) {
	_, ok := actor.Explicit(context.Background())
	assert.False(t, ok, "no actor set is not a user")

	_, ok = actor.Explicit(actor.Set(context.Background(), actor.Actor{ID: "x", Type: "robot"}))
	assert.False(t, ok, "an invalid type does not count")

	want := actor.Actor{ID: "u1", Type: actor.TypeUser}
	got, ok := actor.Explicit(actor.Set(context.Background(), want))
	assert.True(t, ok)
	assert.Equal(t, want, got)
}
