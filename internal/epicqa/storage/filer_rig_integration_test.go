//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditstorage "iamhero.dev/internal/audit/storage"
	"iamhero.dev/internal/epicqa/filing"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/internal/epicqa/wire"
	"iamhero.dev/internal/event"
	projectmodel "iamhero.dev/internal/project/model"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// filerRig is the filer as it is wired, on real stores: a project, an epic with one
// subtask in progress, and the stores of tasks and rounds on one database.
type filerRig struct {
	t      *testing.T
	ctx    context.Context
	ses    *mg.Session
	tasks  *taskstore.MongoStorage
	svc    *tasksvc.TaskService
	rounds *storage.Store
	epic   *taskmodel.Task
	child  *taskmodel.Task
	filer  *filing.Filer
}

// filerIndexes is a package function: DatabaseWith keeps a database by its name.
func filerIndexes(s *mg.Session) error {
	if err := taskstore.NewMongoStorage(s, zap.NewNop()).EnsureIndexes(context.Background()); err != nil {
		return err
	}
	return storage.New(s).EnsureIndexes(context.Background())
}

func newFilerRig(t *testing.T) *filerRig {
	log := zap.NewNop()
	ses := dockermongo.DatabaseWith(t, filerIndexes)
	r := &filerRig{t: t, ses: ses, tasks: taskstore.NewMongoStorage(ses, log), rounds: storage.New(ses)}
	svc, err := tasksvc.New(tasksvc.Config{
		Storage: r.tasks, ProjectStorage: projectstore.NewMongoStorage(ses, log), Publisher: event.NewNoopPublisher(log),
		AuditService: auditstorage.NewMongoStorage(ses, log), Logger: log,
	})
	require.NoError(t, err)
	r.svc = svc
	r.ctx, r.epic = r.project("alice", "Price list")
	r.child = r.create(&task.CreateInput{ProjectID: r.epic.ProjectID.Hex(), ParentTaskID: r.epic.ID.Hex(), Title: "Show the list"})
	r.move(r.child, taskmodel.StatusInProgress)
	notes, err := tasksvc.NewCommentService(tasksvc.CommentConfig{
		Storage: taskstore.NewCommentMongoStorage(ses, log), TaskStorage: r.tasks, Publisher: event.NewNoopPublisher(log), Logger: log,
	})
	require.NoError(t, err)
	r.filer = wire.Filer(ses, svc, notes, "https://hub.example", log)
	return r
}

// project makes a project DEMO of the tenant with its epic.
func (r *filerRig) project(tenantID, title string) (context.Context, *taskmodel.Task) {
	ctx := tenant.Set(r.t.Context(), tenantID)
	p := &projectmodel.Project{TenantID: tenantID, Name: "Shop", Key: "DEMO"}
	require.NoError(r.t, projectstore.NewMongoStorage(r.ses, zap.NewNop()).Create(ctx, p))
	epic, err := r.svc.Create(ctx, &task.CreateInput{ProjectID: p.ID.Hex(), Title: title})
	require.NoError(r.t, err)
	return ctx, epic
}

func (r *filerRig) create(in *task.CreateInput) *taskmodel.Task {
	t, err := r.svc.Create(r.ctx, in)
	require.NoError(r.t, err)
	return t
}

func (r *filerRig) move(t *taskmodel.Task, status string) {
	why := "not needed"
	_, err := r.svc.Update(r.ctx, t.ID.Hex(), &task.UpdateInput{Status: &status, Reason: &why})
	require.NoError(r.t, err)
}

// round stores a round of the epic as it is now and ends it with the findings.
func (r *filerRig) round(state string, found ...model.Finding) *model.Round {
	r.t.Helper()
	subs, err := r.tasks.FindByParentID(r.ctx, r.epic.ID)
	require.NoError(r.t, err)
	epic, err := r.tasks.FindByID(r.ctx, r.epic.ID)
	require.NoError(r.t, err)
	prev, _ := r.rounds.Latest(r.ctx, r.epic.ID, false)
	n := 1
	if prev != nil {
		n = prev.Number + 1
	}
	rd := &model.Round{ID: bson.NewObjectID(), TenantID: tenant.Get(r.ctx), ProjectID: epic.ProjectID, EpicID: epic.ID, EpicKey: epic.Key, Number: n,
		State: model.StateWalking, Contract: model.Freeze(epic, nil, subs), Repo: "acme/shop", SHA: "a1a1a1a1", RunID: bson.NewObjectID(), CreatedAt: utc.Now()}
	require.NoError(r.t, r.rounds.Add(r.ctx, rd))
	ok, err := r.rounds.End(r.ctx, rd.ID, &model.End{State: state, Posted: true, Findings: found}, utc.Now())
	require.NoError(r.t, err)
	require.True(r.t, ok)
	return r.stored(rd.ID)
}

func (r *filerRig) stored(id bson.ObjectID) *model.Round {
	got, err := r.rounds.ByID(r.ctx, id)
	require.NoError(r.t, err)
	return got
}

// file runs the workflow's steps once, as FileWorkflow does.
func (r *filerRig) file(id bson.ObjectID) (filing.Step, error) {
	step, err := r.filer.Link(r.ctx, id)
	for err == nil && step.Pending > 0 && step.Changed == "" {
		step, err = r.filer.Write(r.ctx, id)
	}
	return step, err
}

func found(kind, issue string) model.Finding {
	f := model.Finding{Kind: kind, Role: "owner", Step: "opened the list", Item: "S1", Issue: issue, What: "the list was empty", Evidence: "GET /prices 200, 0 rows"}
	if kind == model.KindGap {
		f.Question, f.Proposal = "May a member edit a price?", "No, only the owner."
	}
	f.Key = fmt.Sprintf("DEMO-1/%s/%s/%s", kind, f.Item, issue)
	return f
}

// defects are the epic's subtasks that have a finding key.
func (r *filerRig) defects() []*taskmodel.Task {
	r.t.Helper()
	all, err := r.tasks.FindByParentID(r.ctx, r.epic.ID)
	require.NoError(r.t, err)
	var out []*taskmodel.Task
	for _, t := range all {
		if t.Finding != "" {
			out = append(out, t)
		}
	}
	return out
}

func (r *filerRig) epicNow() *taskmodel.Task {
	r.t.Helper()
	e, err := r.tasks.FindByIDWithDeleted(r.ctx, r.epic.ID)
	require.NoError(r.t, err)
	return e
}

// states are the records of the round as key: state.
func states(rd *model.Round) map[string]string {
	out := map[string]string{}
	for _, f := range rd.Filings {
		out[f.Key] = f.State
	}
	return out
}

// ask adds question n of another asker, as the epic stands.
func (r *filerRig) ask(n int, gap string) {
	r.t.Helper()
	q := &taskmodel.Question{ID: fmt.Sprintf("Q%d", n), Text: "old", Gap: gap, AskedAt: utc.Now()}
	ok, err := r.tasks.AddGapQuestion(r.ctx, r.epic.ID, n-1, q)
	require.NoError(r.t, err)
	require.True(r.t, ok)
}

// fill gives the epic n answered questions.
func (r *filerRig) fill(n int) {
	r.t.Helper()
	for i := range n {
		q := &taskmodel.Question{ID: fmt.Sprintf("Q%d", i+1), Text: "old", Answer: "yes", AnsweredWith: taskmodel.AnswerOwn, Gap: fmt.Sprintf("old-%d", i), AskedAt: utc.Now()}
		ok, err := r.tasks.AddGapQuestion(r.ctx, r.epic.ID, i, q)
		require.NoError(r.t, err)
		require.True(r.t, ok)
	}
}
