//go:build integration

package storage_test

import (
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/search"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
)

// The plan is the guard, not a stopwatch: a busy CI runner takes longer with the right query.
func (s *TaskStorageSuite) TestDuplicateLookupPlan() {
	const tenant = "duplicate-budget"
	ctx := tenantCtx(tenant)
	project := bson.NewObjectID()
	var docs []*model.Task
	for i := range 2000 {
		item := s.newTask(tenant, fmt.Sprintf("DEMO-%d", i+1), project)
		item.Title = fmt.Sprintf("CI build for package %d", i)
		item.Description = strings.Repeat("Go tests on the build machine. ", 60)
		if i >= 200 {
			item.Status = model.StatusDone
		}
		if i == 0 {
			item.Title = "CI on builder: shared Go build cache gets 12 GB instead of 5 so pull requests stop compiling everything again"
		}
		item.SearchTokens = search.IndexTokens(item)
		docs = append(docs, item)
	}
	_, err := s.ses.Collection("tasks").InsertMany(ctx, docs)
	s.Require().NoError(err)
	q := service.NewSearchQueryService(s.store)
	for _, title := range []string{docs[0].Title, "Raise the CI Go build cache on builder from 5 to 12 GB"} {
		got, err := q.OpenCandidates(ctx, project, title)
		s.Require().NoError(err)
		var keys []string
		for _, item := range got {
			keys = append(keys, item.Key)
		}
		s.Require().Contains(keys, docs[0].Key)
	}

	db := s.ses.Collection("tasks").Database()
	s.Require().NoError(db.RunCommand(ctx, bson.D{{Key: "profile", Value: 2}}).Err())
	_, err = q.OpenCandidates(ctx, project, docs[0].Title)
	s.Require().NoError(db.RunCommand(ctx, bson.D{{Key: "profile", Value: 0}}).Err())
	s.Require().NoError(err)
	var plan struct {
		Examined int `bson:"docsExamined"`
	}
	err = db.Collection("system.profile").FindOne(ctx, bson.D{
		{Key: "command.filter.tenantID", Value: tenant},
		{Key: "command.filter.projectID", Value: project},
		{Key: "command.hint", Value: bson.D{{Key: "tenantID", Value: 1}, {Key: "status", Value: 1}, {Key: "projectID", Value: 1}, {Key: "number", Value: -1}}},
	}).Decode(&plan)
	s.Require().NoError(err)
	s.Positive(plan.Examined)
	s.LessOrEqual(plan.Examined, 200)
}
