//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Confirming clears byAgent on that one link only; another tenant cannot
// confirm it, and a missing link is NotFound (HERO-274).
func (s *TaskStorageSuite) TestConfirmLink_ClearsByAgentOnThatLinkOnly() {
	ctx := tenantCtx("tenant-confirm")
	t := s.newTask("tenant-confirm", "CNF-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	for _, u := range []string{"vault:v/a.md", "vault:v/b.md"} {
		s.Require().NoError(s.store.AddLink(ctx, t.ID, model.Link{URL: u, Kind: "note", ByAgent: true}, model.LinkChange{Label: u}))
	}

	s.Require().NoError(s.store.ConfirmLink(ctx, t.ID, "vault:v/a.md", "tenant-confirm"))
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.False(got.Links[0].ByAgent)
	s.True(got.Links[1].ByAgent, "the other agent link stays pending")

	err = s.store.ConfirmLink(tenantCtx("tenant-other"), t.ID, "vault:v/b.md", "tenant-other")
	s.Require().Error(err, "another tenant cannot confirm it")
	err = s.store.ConfirmLink(ctx, t.ID, "vault:v/none.md", "tenant-confirm")
	s.Equal(404, errx.HTTPStatus(err), "missing link is NotFound, got %v", err)
}

// In a shared tenant the write itself refuses a vault link another member
// added: neither a re-add nor a confirm by bob touches alice's.
func (s *TaskStorageSuite) TestVaultLink_OnlyItsPersonChangesIt() {
	ctx := tenantCtx("team-links")
	t := s.newTask("team-links", "OWN-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	add := func(url, person, title string) error {
		return s.store.AddLink(ctx, t.ID, model.Link{URL: url, Title: title, ByAgent: true, ByPerson: person}, model.LinkChange{Label: url})
	}
	s.Require().NoError(add("vault:v/a.md", "alice", "hers"))
	s.Equal(409, errx.HTTPStatus(add("vault:v/a.md", "bob", "his")))
	s.Equal(404, errx.HTTPStatus(s.store.ConfirmLink(ctx, t.ID, "vault:v/a.md", "bob")))
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Len(got.Links, 1)
	s.Equal("alice", got.Links[0].ByPerson)
	s.True(got.Links[0].ByAgent)

	s.Require().NoError(add("vault:v/a.md", "alice", "renamed"))
	s.Require().NoError(s.store.ConfirmLink(ctx, t.ID, "vault:v/a.md", "alice"))
	s.Require().NoError(add("https://example.com/x", "alice", "web"))
	s.Require().NoError(add("https://example.com/x", "bob", "web renamed"), "a web link is shared")
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Len(got.Links, 2)
	s.Equal("renamed", got.Links[0].Title)
	s.False(got.Links[0].ByAgent)
	s.Equal("web renamed", got.Links[1].Title)
}
