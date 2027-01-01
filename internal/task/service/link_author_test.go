package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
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

// In a shared tenant a vault link belongs to the person who added it (for an
// agent, the maker of its key); a member who resends the list or edits the
// source does not become its owner.
func TestLinkPerson_SharedTenant(t *testing.T) {
	team := tenant.Set(context.Background(), "team")
	alice := actor.WithPerson(actor.Set(team, actor.Actor{ID: "alice", Type: actor.TypeUser}), "alice")
	bobsAgent := actor.WithOwner(actor.Set(team, actor.Actor{ID: "tok", Type: actor.TypeAgent}), "bob")

	links := []model.Link{{URL: "vault:notes/a.md"}}
	stampLinkAuthors(alice, nil, links)
	assert.Equal(t, "alice", links[0].ByPerson)
	resent := []model.Link{{URL: "vault:notes/a.md"}, {URL: "vault:notes/b.md"}}
	stampLinkAuthors(bobsAgent, links, resent)
	assert.Equal(t, "alice", resent[0].ByPerson)
	assert.Equal(t, "bob", resent[1].ByPerson)
	assert.True(t, resent[1].ByAgent)

	tk := &model.Task{TenantID: "team"}
	src := func(title, url string) *task.UpdateInput {
		return &task.UpdateInput{Source: &model.Source{Title: title, URL: url}}
	}
	require.NoError(t, applySource(alice, tk, src("sync", "vault:notes/a.md")))
	require.NoError(t, applySource(bobsAgent, tk, src("renamed", "vault:notes/a.md")))
	assert.Equal(t, "alice", tk.Source.ByPerson, "an edited title keeps whose file it is")
	require.NoError(t, applySource(bobsAgent, tk, src("renamed", "vault:notes/c.md")))
	assert.Equal(t, "bob", tk.Source.ByPerson)
}
