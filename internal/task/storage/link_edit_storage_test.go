//go:build integration

package storage_test

import (
	"fmt"
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

func (s *TaskStorageSuite) TestLinks_ConcurrentAddsKeepAll() {
	ctx := tenantCtx("tenant-links")
	t := s.newTask("tenant-links", "LNK-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	// An edited task has links: null (Update writes the nil slice); $push
	// must still work (prod bug on first deploy).
	s.Require().NoError(s.store.Update(ctx, t))

	var wg sync.WaitGroup
	errs := make([]error, 10)
	for i := range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			u := fmt.Sprintf("https://example.com/%d", i)
			errs[i] = s.store.AddLink(ctx, t.ID, model.Link{URL: u, Kind: "other"}, model.LinkChange{Label: u, By: "agent"})
		}()
	}
	wg.Wait()
	for _, err := range errs {
		s.Require().NoError(err)
	}
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Len(got.Links, 10, "two writers must not drop each other's links")
	s.Len(got.LinkHistory, 10)

	// Same URL updates in place, no new log entry.
	s.Require().NoError(s.store.AddLink(ctx, t.ID, model.Link{URL: "https://example.com/3", Title: "three", Kind: "pr"}, model.LinkChange{}))
	s.Require().NoError(s.store.RemoveLink(ctx, t.ID, "https://example.com/0", model.LinkChange{Label: "x", Removed: true}))
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Len(got.Links, 9)
	s.Len(got.LinkHistory, 11)
	for _, l := range got.Links {
		if l.URL == "https://example.com/3" {
			s.Equal("three", l.Title)
		}
	}

	err = s.store.RemoveLink(ctx, t.ID, "https://example.com/missing", model.LinkChange{})
	s.Require().Error(err)
	s.Contains(err.Error(), "no link")

	for i := 10; i < 21; i++ {
		s.Require().NoError(s.store.AddLink(ctx, t.ID, model.Link{URL: fmt.Sprintf("https://example.com/%d", i)}, model.LinkChange{}))
	}
	err = s.store.AddLink(ctx, t.ID, model.Link{URL: "https://example.com/over"}, model.LinkChange{})
	s.Require().Error(err)
	s.Contains(err.Error(), "at most 20 links")
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Len(got.Links, model.MaxLinksPerTask, "cap holds")
}

// Another member cannot turn a vault: link into one of their own: the same text
// would then name a file of their vault.
func (s *TaskStorageSuite) TestAddLink_KeepsAnotherMembersVaultLink() {
	ctx := tenantCtx("tenant-vault-links")
	t := s.newTask("tenant-vault-links", "VL-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	s.Require().NoError(s.store.AddLink(ctx, t.ID, model.Link{URL: "vault:Notes/brief.md", ByPerson: "alice"}, model.LinkChange{}))

	err := s.store.AddLink(ctx, t.ID, model.Link{URL: "vault:Notes/brief.md", ByPerson: "bob"}, model.LinkChange{})
	s.Require().ErrorIs(err, model.ErrOthersVaultLink)
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Len(got.Links, 1)
	s.Equal("alice", got.Links[0].ByPerson)
}
