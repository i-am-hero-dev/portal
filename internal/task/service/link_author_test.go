package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// A new link is marked by who adds it; a link already on the task keeps its
// author when an agent resends the whole list (HERO-264).
func TestStampLinkAuthors(t *testing.T) {
	base := tenant.Set(context.Background(), "u1")
	person := actor.Set(base, actor.Actor{ID: "u1", Type: actor.TypeUser})
	agent := actor.Set(base, actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "bot"})

	byPerson := []model.Link{{URL: "vault:v/a.md"}}
	stampLinkAuthors(person, nil, byPerson)
	assert.False(t, byPerson[0].ByAgent)

	// The agent resends the person's link and adds one of its own.
	resent := []model.Link{{URL: "vault:v/a.md"}, {URL: "vault:v/secret.md"}}
	stampLinkAuthors(agent, byPerson, resent)
	assert.False(t, resent[0].ByAgent, "the person's link stays the person's")
	assert.True(t, resent[1].ByAgent)
}
