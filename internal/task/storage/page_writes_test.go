//go:build integration

package storage_test

import (
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// What the task page writes matches nothing for another tenant that knows the ids.
func (s *TaskStorageSuite) TestPageWrites_OtherTenantMatchesNothing() {
	owner, other := tenantCtx("tenant-page"), tenantCtx("tenant-other")
	t := s.newTask("tenant-page", "PAGE-1", bson.NewObjectID())
	t.Questions = []model.Question{{ID: "Q1", Text: "Which color?"}}
	t.Links = []model.Link{{URL: "https://example.com/doc", ByAgent: true}}
	t.Claim = &model.Claim{ActorID: "alice", ClaimedAt: utc.Now(), ExpiresAt: utc.Now().Add(time.Hour)}
	s.Require().NoError(s.store.Create(owner, t))
	comments := storage.NewCommentMongoStorage(s.ses, zap.NewNop())
	note := &model.Comment{TenantID: "tenant-page", TaskID: t.ID, Body: "a comment"}
	s.Require().NoError(comments.Create(owner, note))
	before, err := s.store.FindByID(owner, t.ID)
	s.Require().NoError(err)

	mine := *before
	mine.Title = "Taken over"
	link := model.Link{URL: "https://example.com/doc"}
	for name, c := range map[string]struct{ err, want error }{
		"update":           {s.store.Update(other, &mine), task.ErrTaskNotFound},
		"delete":           {s.store.SoftDelete(other, t.ID), task.ErrTaskNotFound},
		"verdict":          {s.store.SetVerdict(other, t.ID, model.ScenarioRevs{}, "S1", &model.ScenarioVerdict{ID: "S1"}, model.ScenarioChange{}), task.ErrAnswersChanged},
		"delete comment":   {comments.SoftDelete(other, note.ID), task.ErrCommentNotFound},
		"add link":         {s.store.AddLink(other, t.ID, link, model.LinkChange{}), task.ErrTaskNotFound},
		"remove link":      {s.store.RemoveLink(other, t.ID, link.URL, model.LinkChange{}), task.ErrTaskNotFound},
		"confirm link":     {s.store.ConfirmLink(other, t.ID, link.URL, "bob"), task.ErrTaskNotFound},
		"release":          {s.store.ClearClaim(other, t.ID, "bob", "bob", true), task.ErrTaskNotFound},
		"add reference":    {s.store.AddReference(other, t.ID, &model.Reference{URL: "https://example.com/issue"}), task.ErrTaskNotFound},
		"remove reference": {s.store.RemoveReference(other, t.ID, "https://example.com/issue"), task.ErrTaskNotFound},
	} {
		s.ErrorIs(c.err, c.want, name)
	}
	s.Equal(409, errx.HTTPStatus(s.store.SetScenarios(other, t.ID, 0, []model.Scenario{{ID: "S1"}}, 1, nil)), "scenarios")
	s.Equal(409, errx.HTTPStatus(s.store.AnswerQuestion(other, t.ID, "Q1", "Blue", "", utc.Now(), nil)), "answer")
	s.Equal(404, errx.HTTPStatus(s.store.SetProdChecks(other, t.ID, []model.ProdCheck{{ScenarioID: "S1"}})), "prod checks")

	after, err := s.store.FindByID(owner, t.ID)
	s.Require().NoError(err)
	s.Equal(before, after)
	_, err = comments.FindByID(owner, note.ID)
	s.NoError(err)
	_, err = s.ses.Collection("task_comments").DeleteMany(owner, bson.M{"_id": note.ID})
	s.Require().NoError(err)
}

// A person reads the refusal of a taken key, so it names the key and nothing of the database.
func (s *TaskStorageSuite) TestCreate_TakenKeyInPlainWords() {
	ctx := tenantCtx("tenant-taken")
	projectID := bson.NewObjectID()
	s.Require().NoError(s.store.Create(ctx, s.newTask("tenant-taken", "DEMO-1", projectID)))

	err := s.store.Create(ctx, s.newTask("tenant-taken", "DEMO-1", projectID))
	s.Require().ErrorContains(err, "DEMO-1 is already taken")
	for _, internal := range []string{"E11000", "tenant", "duplicate key", "index", "test_tasks"} {
		s.NotContains(err.Error(), internal)
	}
}

// The rows of the subtask list are one read, also of more than the database
// sends in its first batch, in the order of the whole tasks,
// without their long texts, and only of the caller's tenant.
func (s *TaskStorageSuite) TestFindSubtaskRows() {
	ctx := tenantCtx("tenant-rows")
	parent, projectID := bson.NewObjectID(), bson.NewObjectID()
	const many = 120
	for i := range many {
		t := s.newTask("tenant-rows", "ROW-"+strconv.Itoa(i+1), projectID)
		t.ParentTaskID, t.DependencyOrder, t.Description = &parent, many-i, "a long text"
		s.Require().NoError(s.store.Create(ctx, t))
	}
	whole, err := s.store.FindByParentID(ctx, parent)
	s.Require().NoError(err)

	measured, stats := mg.WithOpStats(ctx)
	rows, err := s.store.FindSubtaskRows(measured, parent)
	s.Require().NoError(err)
	s.EqualValues(1, stats.Ops())
	s.Require().Len(rows, many)
	for i := range rows {
		s.Equal(whole[i].ID, rows[i].ID, "the same order")
		s.Empty(rows[i].Description)
	}
	other, err := s.store.FindSubtaskRows(tenantCtx("somebody"), parent)
	s.Require().NoError(err)
	s.Empty(other)
}
