//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
)

// linkedTask is a task whose single link has the key of url (as the
// service stores it).
func (s *TaskStorageSuite) linkedTask(tenantID, key string, project bson.ObjectID, status, url string) *model.Task {
	t := s.newTask(tenantID, key, project)
	t.Status = status
	t.Links = []model.Link{{URL: url, Key: model.LinkKey(url)}}
	return t
}

// ListByLink finds open and done tasks of the tenant, newest first, and
// leaves out cancelled, deleted, other-tenant and other-link tasks.
func (s *TaskStorageSuite) TestFindByLinkKey_OpenAndDoneNewestFirst() {
	ctx := tenantCtx("tenant-link")
	proj := bson.NewObjectID()
	url := "obsidian://open?vault=v&file=meetings%2Fstandup"
	older := s.linkedTask("tenant-link", "L-1", proj, "done", url)
	newer := s.linkedTask("tenant-link", "L-2", proj, "todo", url+"#12:40") // same key: fragment ignored
	cancelled := s.linkedTask("tenant-link", "L-3", proj, model.StatusCancelled, url)
	deleted := s.linkedTask("tenant-link", "L-4", proj, "todo", url)
	elsewhere := s.linkedTask("tenant-link", "L-5", proj, "todo", "https://example.com/other")
	foreign := s.linkedTask("tenant-other", "L-6", proj, "todo", url)
	for _, t := range []*model.Task{older, newer, cancelled, deleted, elsewhere} {
		s.Require().NoError(s.store.Create(ctx, t))
		time.Sleep(5 * time.Millisecond) // createdAt has millisecond precision; the order is asserted
	}
	s.Require().NoError(s.store.Create(tenantCtx("tenant-other"), foreign))
	s.Require().NoError(s.store.SoftDelete(ctx, deleted.ID))

	got, err := s.store.FindByLinkKey(ctx, model.LinkKey(url), 200)
	s.Require().NoError(err)
	keys := make([]string, 0, len(got))
	for _, t := range got {
		keys = append(keys, t.Key)
	}
	s.Equal([]string{"L-2", "L-1"}, keys)

	counts, err := s.store.CountByLinkKeys(ctx, []string{model.LinkKey(url), model.LinkKey("https://example.com/other"), "https://nobody.example/"})
	s.Require().NoError(err)
	s.Equal(map[string]int{model.LinkKey(url): 2, model.LinkKey("https://example.com/other"): 1}, counts)

	limited, err := s.store.FindByLinkKey(ctx, model.LinkKey(url), 1)
	s.Require().NoError(err)
	s.Len(limited, 1, "the limit caps the list")
}

// A task holding two URLs with the same key counts once.
func (s *TaskStorageSuite) TestCountByLinkKeys_TaskCountsOnce() {
	ctx := tenantCtx("tenant-link-dup")
	t := s.linkedTask("tenant-link-dup", "D-1", bson.NewObjectID(), "todo", "https://example.com/a")
	t.Links = append(t.Links, model.Link{URL: "https://example.com/a/", Key: model.LinkKey("https://example.com/a/")})
	s.Require().NoError(s.store.Create(ctx, t))

	counts, err := s.store.CountByLinkKeys(ctx, []string{model.LinkKey("https://example.com/a")})
	s.Require().NoError(err)
	s.Equal(1, counts[model.LinkKey("https://example.com/a")])
}

// A Work-only token must not see Home tasks through either lookup.
func (s *TaskStorageSuite) TestFindByLinkKey_AreaScope() {
	base := tenantCtx("tenant-link-scope")
	work, home := bson.NewObjectID(), bson.NewObjectID()
	url := "https://github.com/acme/app/pull/42"
	s.Require().NoError(s.store.Create(base, s.linkedTask("tenant-link-scope", "WORK-1", work, "todo", url)))
	s.Require().NoError(s.store.Create(base, s.linkedTask("tenant-link-scope", "HOME-1", home, "done", url)))
	ctx := areascope.With(base, &areascope.Scope{Areas: []string{"Work"}, ProjectIDs: []bson.ObjectID{work}})

	got, err := s.store.FindByLinkKey(ctx, model.LinkKey(url), 200)
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Equal("WORK-1", got[0].Key)

	counts, err := s.store.CountByLinkKeys(ctx, []string{model.LinkKey(url)})
	s.Require().NoError(err)
	s.Equal(1, counts[model.LinkKey(url)], "the home task is not counted either")

	all, err := s.store.FindByLinkKey(base, model.LinkKey(url), 200)
	s.Require().NoError(err)
	s.Len(all, 2, "an unlimited request sees both")
}
