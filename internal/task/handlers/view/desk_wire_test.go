package view_test

import (
	"context"

	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

func (d *desk) wireTasks() {
	any, id := mock.Anything, d.task.ID.Hex()
	// The page also reads the parent of its task.
	known := mock.MatchedBy(func(got string) bool { return got == id || got == d.task.ParentTaskID.Hex() })
	created := mock.MatchedBy(func(in *task.CreateInput) bool { // a new task of the project, or a subtask of this one
		return in.ProjectID == d.task.ProjectID.Hex() || in.ParentTaskID == id
	})
	e := d.svc.EXPECT()
	read := func(name string) func(context.Context, string) (*model.Task, error) {
		return func(ctx context.Context, _ string) (*model.Task, error) { return d.answer(ctx, name, false) }
	}
	e.GetByID(any, known).RunAndReturn(read("GetByID")).Maybe()
	e.Release(any, id).RunAndReturn(func(ctx context.Context, _ string) (*model.Task, error) { return d.answer(ctx, "Release", true) }).Maybe()
	e.ListSubtasks(any, known).RunAndReturn(func(ctx context.Context, _ string) ([]*model.Task, error) {
		return nil, d.call(ctx, "ListSubtasks", false)
	}).Maybe()
	e.Create(any, created).RunAndReturn(func(ctx context.Context, _ *task.CreateInput) (*model.Task, error) {
		return d.answer(ctx, "Create", true)
	}).Maybe()
	e.Update(any, id, any).RunAndReturn(func(ctx context.Context, _ string, _ *task.UpdateInput) (*model.Task, error) {
		return d.answer(ctx, "Update", true)
	}).Maybe()
	e.Delete(any, id).RunAndReturn(func(ctx context.Context, _ string) error { return d.call(ctx, "Delete", true) }).Maybe()
	e.ReorderSubtask(any, id, 1).RunAndReturn(func(ctx context.Context, _ string, _ int) error {
		return d.call(ctx, "ReorderSubtask", true)
	}).Maybe()
	e.AddReference(any, id, "https://github.com/acme/app/issues/8", any).RunAndReturn(func(ctx context.Context, _, _, _ string) (*model.Reference, error) {
		return &model.Reference{}, d.call(ctx, "AddReference", true)
	}).Maybe()
	e.RemoveReference(any, id, refURL).RunAndReturn(func(ctx context.Context, _, _ string) error {
		return d.call(ctx, "RemoveReference", true)
	}).Maybe()
}

func (d *desk) wireOthers() {
	any, id := mock.Anything, d.task.ID.Hex()
	d.links.EXPECT().ConfirmLink(any, id, linkURL).RunAndReturn(func(ctx context.Context, _, _ string) (*model.Task, error) {
		return d.answer(ctx, "ConfirmLink", true)
	}).Maybe()

	c := d.comments.EXPECT()
	c.Create(any, id, any).RunAndReturn(func(ctx context.Context, _, _ string) (*model.Comment, error) {
		return d.comment, d.call(ctx, "Comment", true)
	}).Maybe()
	c.CreateTyped(any, id, any, any).RunAndReturn(func(ctx context.Context, _, _, _ string) (*model.Comment, error) {
		return d.comment, d.call(ctx, "Comment", true)
	}).Maybe()
	c.Delete(any, d.comment.ID.Hex()).RunAndReturn(func(ctx context.Context, _ string) error { return d.call(ctx, "DeleteComment", true) }).Maybe()
	c.ListByTask(any, id).RunAndReturn(func(ctx context.Context, _ string) ([]*model.Comment, error) {
		return nil, d.call(ctx, "ListByTask", false)
	}).Maybe()

	s := d.editor.EXPECT()
	s.SetScenarios(any, id, any).RunAndReturn(func(ctx context.Context, _ string, _ []task.ScenarioInput) (*model.Task, error) {
		return d.answer(ctx, "SetScenarios", true)
	}).Maybe()
	s.SetVerdict(any, id, any, "S1", any, any).RunAndReturn(func(ctx context.Context, _ string, _ model.ScenarioRevs, _, _, _ string) (*model.Task, error) {
		return d.answer(ctx, "SetVerdict", true)
	}).Maybe()
	s.CanMoveTo(any, id, any).RunAndReturn(func(ctx context.Context, _, _ string) error { return d.call(ctx, "CanMoveTo", false) }).Maybe()
	d.checks.EXPECT().RunProdChecks(any, id).RunAndReturn(func(ctx context.Context, _ string) (string, error) {
		return "run", d.call(ctx, "RunProdChecks", true)
	}).Maybe()
	d.answers.EXPECT().AnswerQuestion(any, id, "Q1", "Green", any).RunAndReturn(func(ctx context.Context, _, _, _ string, _ bool) (*model.Task, *model.Question, error) {
		got, err := d.answer(ctx, "AnswerQuestion", true)
		return got, &d.task.Questions[0], err
	}).Maybe()
	d.answers.EXPECT().AskAgain(any, id, "Q1").RunAndReturn(func(ctx context.Context, _, _ string) (*model.Task, error) {
		return d.answer(ctx, "AskAgain", true)
	}).Maybe()
	d.mover.EXPECT().SetParent(any, id, d.other).RunAndReturn(func(ctx context.Context, _, _ string) (*model.Task, error) {
		return d.answer(ctx, "SetParent", true)
	}).Maybe()
}
