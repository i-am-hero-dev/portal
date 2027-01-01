//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// Update rewrites links and pushes the log entries in one write; the log
// is capped at MaxLinkHistory (newest kept) and a plain update leaves it alone.
func (s *TaskStorageSuite) TestUpdate_LogsLinkChanges() {
	ctx := tenantCtx("tenant-linklog")
	t := s.newTask("tenant-linklog", "LNK-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))

	t.Links = []model.Link{{Title: "Standup", URL: "https://a.example/x"}}
	t.PendingLinkLog = []model.LinkChange{{Label: "Standup", By: "work agent", At: t.CreatedAt}}
	s.Require().NoError(s.store.Update(ctx, t))

	t.Links = nil
	t.PendingLinkLog = []model.LinkChange{{Label: "Standup", Removed: true, By: "you", At: t.CreatedAt}}
	s.Require().NoError(s.store.Update(ctx, t))

	t.PendingLinkLog = nil
	t.Title = "retitled"
	s.Require().NoError(s.store.Update(ctx, t))

	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Empty(got.Links)
	s.Require().Len(got.LinkHistory, 2, "the third update pushed nothing and did not wipe the log")
	s.Equal("work agent", got.LinkHistory[0].By)
	s.True(got.LinkHistory[1].Removed)
}

func (s *TaskStorageSuite) TestUpdate_LinkLogIsCapped() {
	ctx := tenantCtx("tenant-linkcap")
	t := s.newTask("tenant-linkcap", "LNK-2", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))

	for i := 0; i < model.MaxLinkHistory+5; i++ {
		t.PendingLinkLog = []model.LinkChange{{Label: "l", By: "you", At: t.CreatedAt}}
		s.Require().NoError(s.store.Update(ctx, t))
	}
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Len(got.LinkHistory, model.MaxLinkHistory)
}

// A source survives a round trip through Update/Find with its time, offset
// and quote, a source entry lands in the same log as link entries, and
// clearing it reads back nil.
func (s *TaskStorageSuite) TestUpdate_SourceRoundTrip() {
	ctx := tenantCtx("tenant-source")
	t := s.newTask("tenant-source", "SRC-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))

	at := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	t.Source = &model.Source{
		Kind: model.SourceKindMeeting, Title: "Garden club call", At: &at, Offset: 4395,
		Quote: "order the seeds in March", URL: "obsidian://open?vault=v&file=m", Note: "n",
	}
	t.PendingLinkLog = []model.LinkChange{{Label: "Garden club call", Source: true, By: "you", At: at}}
	s.Require().NoError(s.store.Update(ctx, t))

	found, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().NotNil(found.Source)
	s.Equal(t.Source.Offset, found.Source.Offset)
	s.Equal(t.Source.Quote, found.Source.Quote)
	s.Equal(t.Source.URL, found.Source.URL)
	s.True(at.Equal(*found.Source.At))
	s.Require().Len(found.LinkHistory, 1)
	s.True(found.LinkHistory[0].Source)

	found.Source = nil
	found.PendingLinkLog = nil
	s.Require().NoError(s.store.Update(ctx, found))
	again, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Nil(again.Source)
}
