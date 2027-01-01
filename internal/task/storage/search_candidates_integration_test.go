//go:build integration

package storage_test

import (
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/search"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/mg"
)

// Candidates come from the stored words: a word prefix ("deplo"), a
// Ukrainian form ("пошуку" finds "пошук…"), a tag added later and an edited
// title all match; deleted and other-tenant tasks never do.
func (s *TaskStorageSuite) TestFindSearchCandidates_ByStoredWords() {
	ctx := tenantCtx("tenant-search")
	proj := bson.NewObjectID()
	deploy := s.newTask("tenant-search", "S-1", proj)
	deploy.Title = "Deploy the release"
	closed := time.Unix(1700000000, 0).UTC()
	deploy.Status = model.StatusDone
	deploy.StatusHistory = []model.StatusChange{{ChangedAt: closed.Add(-time.Hour)}, {ChangedAt: closed}}
	cyr := s.newTask("tenant-search", "S-2", proj)
	cyr.Title = "Пошуковий індекс"
	tagged := s.newTask("tenant-search", "S-3", proj)
	tagged.Title = "Plain title"
	edited := s.newTask("tenant-search", "S-4", proj)
	edited.Title = "old words"
	deleted := s.newTask("tenant-search", "S-5", proj)
	deleted.Title = "Deploy again"
	foreign := s.newTask("tenant-other-search", "S-6", proj)
	foreign.Title = "Deploy elsewhere"
	for _, t := range []*model.Task{deploy, cyr, tagged, edited, deleted} {
		s.Require().NoError(s.store.Create(ctx, t))
	}
	s.Require().NoError(s.store.Create(tenantCtx("tenant-other-search"), foreign))
	s.Require().NoError(s.store.SoftDelete(ctx, deleted.ID))
	s.Require().NoError(s.store.SetTag(ctx, tagged.ID, model.TagPair{Key: "client", Value: "acme"}, "alice", ""))
	edited.Title = "rollout plan"
	s.Require().NoError(s.store.Update(ctx, edited))

	keys := func(q string) []string {
		exact, prefixes := search.CandidateTerms(q)
		got, err := s.store.FindSearchCandidates(ctx, exact, prefixes, "", 300)
		s.Require().NoError(err)
		out := make([]string, 0, len(got))
		for _, t := range got {
			out = append(out, t.Key)
		}
		return out
	}
	s.Equal([]string{"S-1"}, keys("deplo"))
	s.Equal([]string{"S-2"}, keys("пошуку"))
	s.Equal([]string{"S-3"}, keys("acme"))
	s.Equal([]string{"S-4"}, keys("rollout"))
	s.Empty(keys("old words"), "the edited title's old words are gone")
	s.Empty(keys("!!"), "a query with no usable word reads nothing")

	byKeys, err := s.store.FindByKeys(ctx, []string{"S-1", "S-5", "S-6", "S-9"})
	s.Require().NoError(err)
	s.Len(byKeys, 1, "deleted, foreign and unknown keys are left out")
	measured, stats := mg.WithOpStats(ctx)
	coverage, err := s.store.FindCoverage(measured, []string{"S-1", "S-5", "S-6", "S-9"})
	s.Require().NoError(err)
	s.EqualValues(1, stats.Ops())
	s.Require().Len(coverage, 1)
	s.Equal(deploy.ID, coverage[0].ID)
	s.Equal(deploy.TenantID, coverage[0].TenantID)
	s.Equal(proj, coverage[0].ProjectID)
	s.Equal(deploy.Key, coverage[0].Key)
	s.Equal(closed, coverage[0].ClosedSince())
	s.Len(coverage[0].StatusHistory, 1)
	s.Empty(coverage[0].Title)

	byIDs, err := s.store.FindByIDsScoped(ctx, []bson.ObjectID{cyr.ID, deleted.ID, foreign.ID})
	s.Require().NoError(err)
	s.Len(byIDs, 1)
}

func (s *TaskStorageSuite) TestFindSearchCandidates_CapsProjectionWithThreeThousandTasks() {
	ctx := tenantCtx("tenant-search-cap")
	proj := bson.NewObjectID()
	docs := make([]any, 0, 3000)
	for i := range cap(docs) {
		t := s.newTask("tenant-search-cap", fmt.Sprintf("CAP-%d", i+1), proj)
		t.Title = "Deployment"
		t.Description = "Deployment runbook for the release"
		t.DependsOn = []bson.ObjectID{bson.NewObjectID()}
		t.SearchTokens = search.IndexTokens(t)
		docs = append(docs, t)
	}
	_, err := s.ses.Collection("tasks").InsertMany(ctx, docs)
	s.Require().NoError(err)
	ctx, stats := mg.WithOpStats(ctx)
	exact, prefixes := search.CandidateTerms("deploy")
	got, err := s.store.FindSearchCandidates(ctx, exact, prefixes, "", 20)
	s.Require().NoError(err)
	s.Require().Len(got, 20)
	s.EqualValues(1, stats.Ops())
	for _, t := range got {
		s.Equal(proj, t.ProjectID)
		s.Equal("Deployment", t.Title)
		s.Equal("Deployment runbook for the release", t.Description)
		s.Empty(t.DependsOn)
		s.Empty(t.SearchTokens)
	}
}

// A failing search names the error, not the words that were searched for.
func (s *TaskStorageSuite) TestFindSearchCandidates_ErrorHidesTheWords() {
	ctx := tenantCtx("tenant-search-error")
	idx := s.ses.Collection("tasks").Indexes()
	s.Require().NoError(idx.DropOne(ctx, "tenantID_1_searchTokens_1"))
	defer func() { s.Require().NoError(s.store.EnsureIndexes(ctx)) }()
	_, err := s.store.FindSearchCandidates(ctx, nil, []string{"payroll"}, "", 300)
	s.Require().ErrorContains(err, "mongo error")
	s.NotContains(err.Error(), "payroll")
}

// The query names its index. Left to choose, Mongo tries every index starting
// with tenantID, which takes over a second with a query of several words.
func (s *TaskStorageSuite) TestFindSearchCandidates_NamesItsIndex() {
	ctx := tenantCtx("tenant-search-hint")
	db := s.ses.Collection("tasks").Database()
	s.Require().NoError(db.RunCommand(ctx, bson.D{{Key: "profile", Value: 2}}).Err())
	_, err := s.store.FindSearchCandidates(ctx, []string{"in"}, []string{"deplo", "runner"}, "", 300)
	s.Require().NoError(db.RunCommand(ctx, bson.D{{Key: "profile", Value: 0}}).Err())
	s.Require().NoError(err)
	n, err := db.Collection("system.profile").CountDocuments(ctx, bson.D{
		{Key: "command.filter.tenantID", Value: "tenant-search-hint"},
		{Key: "command.hint", Value: bson.D{{Key: "tenantID", Value: 1}, {Key: "searchTokens", Value: 1}}},
	})
	s.Require().NoError(err)
	s.EqualValues(1, n)
}

func (s *TaskStorageSuite) TestFindSearchCandidates_PreserveRelatedBonuses() {
	ctx := tenantCtx("tenant-related")
	projectID := bson.NewObjectID()
	parentID := bson.NewObjectID()
	source := s.newTask("tenant-related", "REL-1", projectID)
	source.Title = "Deployment"
	source.ParentTaskID = &parentID
	source.Links = []model.Link{{Key: "shared", URL: "https://example.test/pull/1"}}
	sibling := s.newTask("tenant-related", "REL-2", projectID)
	sibling.Title = source.Title
	sibling.ParentTaskID = &parentID
	linked := s.newTask("tenant-related", "REL-3", projectID)
	linked.Title = source.Title
	linked.Links = []model.Link{{Key: "shared", URL: "https://example.test/pull/1"}}
	unrelated := s.newTask("tenant-related", "REL-4", projectID)
	unrelated.Title = source.Title
	for _, candidate := range []*model.Task{sibling, linked, unrelated} {
		s.Require().NoError(s.store.Create(ctx, candidate))
	}
	exact, prefixes := search.CandidateTerms(source.Title)
	pool, err := s.store.FindSearchCandidates(ctx, exact, prefixes, "", 20)
	s.Require().NoError(err)
	hits := search.Related(source, pool, 20)
	s.Require().Len(hits, 2, "one shared word by itself is insufficient")
	s.Equal(linked.Key, hits[0].Task.Key)
	s.Equal(sibling.Key, hits[1].Task.Key)
}

func (s *TaskStorageSuite) TestOpenCandidates_ScopesBeforeLimit() {
	const tenant = "tenant-duplicates"
	ctx := tenantCtx(tenant)
	project, other := bson.NewObjectID(), bson.NewObjectID()
	now := time.Now()
	var docs []*model.Task
	add := func() *model.Task {
		s.T().Helper()
		t := s.newTask(tenant, fmt.Sprintf("DUP-%d", len(docs)+1), project)
		t.Title = "status:done"
		t.SearchTokens = search.IndexTokens(t)
		t.UpdatedAt = now
		docs = append(docs, t)
		return t
	}
	match := add()
	match.UpdatedAt = now.Add(-time.Hour)
	add().TenantID = "other-tenant"
	add().DeletedAt = &now
	add().Status = model.StatusCancelled
	for range task.MaxSearchCandidates + 1 {
		add().Status = model.StatusDone
		add().ProjectID = other
	}
	_, err := s.ses.Collection("tasks").InsertMany(ctx, docs)
	s.Require().NoError(err)

	queries := service.NewSearchQueryService(s.store)
	got, err := queries.OpenCandidates(ctx, project, match.Title)
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Equal(match.Key, got[0].Key)

	start := len(docs)
	for range task.MaxSearchCandidates {
		add()
	}
	_, err = s.ses.Collection("tasks").InsertMany(ctx, docs[start:])
	s.Require().NoError(err)
	got, err = queries.OpenCandidates(ctx, project, match.Title)
	s.Require().NoError(err)
	s.Require().Len(got, task.MaxSearchCandidates)
	for _, candidate := range got {
		s.NotEqual(match.Key, candidate.Key)
	}
}
