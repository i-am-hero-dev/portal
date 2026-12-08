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

	s.Require().NoError(s.store.ConfirmLink(ctx, t.ID, "vault:v/a.md"))
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.False(got.Links[0].ByAgent)
	s.True(got.Links[1].ByAgent, "the other agent link stays pending")

	err = s.store.ConfirmLink(tenantCtx("tenant-other"), t.ID, "vault:v/b.md")
	s.Require().Error(err, "another tenant cannot confirm it")
	err = s.store.ConfirmLink(ctx, t.ID, "vault:v/none.md")
	s.Equal(404, errx.HTTPStatus(err), "missing link is NotFound, got %v", err)
}
