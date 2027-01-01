package filing_test

import (
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/epicqa/filing"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// reading expects the read of the epic, its subtasks and comments that asks for changes.
func (r *rig) reading(epic *taskmodel.Task, subs ...*taskmodel.Task) {
	r.epics.EXPECT().FindByID(mock.Anything, r.epic.ID).Return(epic, nil).Once()
	r.epics.EXPECT().FindByParentID(mock.Anything, r.epic.ID).Return(subs, nil).Once()
	r.comments.EXPECT().FindByTaskID(mock.Anything, r.epic.ID).Return(nil, nil).Once()
}

// merges expects the read of the merges of the epic and the subtasks.
func (r *rig) merges(landed []deliverymodel.Delivery, subs ...*taskmodel.Task) {
	ids := []bson.ObjectID{r.epic.ID}
	for _, s := range subs {
		ids = append(ids, s.ID)
	}
	r.merged.EXPECT().ByTasks(mock.Anything, ids).Return(landed, nil).Once()
}

// unchanged expects the whole question, answered "no change".
func (r *rig) unchanged(subs ...*taskmodel.Task) {
	r.reading(r.epic, subs...)
	r.merges(nil, subs...)
}

func (r *rig) newerCommit() []deliverymodel.Delivery {
	return []deliverymodel.Delivery{{TaskID: r.epic.ID, Commits: []deliverymodel.Commit{{Repo: "acme/shop", SHA: newer, OnDefault: true, At: r.now}}}}
}

const newer = "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"

// absent expects one look for the task of each key that finds none.
func (r *rig) absent(keys ...string) {
	for _, key := range keys {
		r.tasks.EXPECT().FindByFinding(mock.Anything, key).Return(nil, task.ErrTaskNotFound).Once()
	}
}

func (r *rig) found(key string, t *taskmodel.Task) *mock.Call {
	return r.tasks.EXPECT().FindByFinding(mock.Anything, key).Return(t, nil).Once()
}

// settles expects the one move of the record of key to exactly rec.
func (r *rig) settles(rd *model.Round, key string, rec model.Filing) *mock.Call {
	return r.rounds.EXPECT().Settle(mock.Anything, rd.ID, key, &rec, r.now).Return(true, nil).Once()
}

func toTask(t *taskmodel.Task) model.Filing {
	return model.Filing{State: model.FilingFiled, TaskID: &t.ID}
}

// owing is the filed record of a task that the round reopened.
func owing(t *taskmodel.Task) model.Filing {
	return model.Filing{State: model.FilingFiled, TaskID: &t.ID, Owed: true}
}

// owed is the round as read once the record of the reopen of t is filed and owes what
// follows; sent are the effects done.
func owed(rd *model.Round, t *taskmodel.Task, sent ...string) *model.Round {
	out := moved(rd, rd.Filings[0].Key)
	out.Filings[0].TaskID, out.Filings[0].Owed, out.Filings[0].Sent = &t.ID, true, sent
	return out
}

func (r *rig) delivered(rd *model.Round, key string) {
	r.rounds.EXPECT().Delivered(mock.Anything, rd.ID, key).Return(nil).Once()
}

// taskIs expects the read of the reopened task.
func (r *rig) taskIs(t *taskmodel.Task) *mock.Call {
	return r.tasks.EXPECT().FindByIDWithDeleted(mock.Anything, t.ID).Return(t, nil).Once()
}

// acks expects the effect recorded; mine: this call is the first to record it.
func (r *rig) acks(rd *model.Round, key, effect string, mine bool) *mock.Call {
	return r.rounds.EXPECT().Ack(mock.Anything, rd.ID, key, effect).Return(mine, nil).Once()
}

// audits expects the history row, claimed before it is written.
func (r *rig) audits(rd *model.Round, key string, t *taskmodel.Task) {
	claimed := r.acks(rd, key, model.EffectAudit, true)
	r.tasks.EXPECT().AuditQAReopen(mock.Anything, t).Return().Once().NotBefore(claimed)
}

func (r *rig) publishes(rd *model.Round, key string, t *taskmodel.Task) {
	sent := r.tasks.EXPECT().PublishQAReopen(mock.Anything, t).Return(nil).Once()
	r.acks(rd, key, model.EffectEvent, true).NotBefore(sent)
}

// notifies expects the message to the holder, only while the task is in todo.
func (r *rig) notifies(rd *model.Round, key string, t *taskmodel.Task) {
	read := r.taskIs(t)
	r.acks(rd, key, model.EffectNotice, true).NotBefore(read)
	if t.WorkStatus() == taskmodel.StatusTodo && t.DeletedAt == nil {
		r.tasks.EXPECT().NotifyQAReopen(mock.Anything, t).Return().Once()
	}
}

// delivers expects every effect of the reopen of t; comment is what writing it answers.
func (r *rig) delivers(rd *model.Round, key string, t *taskmodel.Task, comment error) {
	r.taskIs(t)
	r.acks(rd, key, model.EffectParent, true)
	if t.DeletedAt == nil {
		r.noted(t, comment)
		r.publishes(rd, key, t)
	} else {
		r.acks(rd, key, model.EffectEvent, true)
	}
	r.acks(rd, key, model.EffectComment, true)
	r.audits(rd, key, t)
	r.notifies(rd, key, t)
	r.delivered(rd, key)
}

func (r *rig) toQuestion(id string) model.Filing {
	return model.Filing{State: model.FilingFiled, EpicID: &r.epic.ID, QuestionID: id}
}

func cancelled(reason string) model.Filing {
	return model.Filing{State: model.FilingCancelled, Reason: reason}
}

func (r *rig) defectInput(rd *model.Round, fd *model.Finding) *task.CreateInput {
	return &task.CreateInput{ProjectID: r.epic.ProjectID.Hex(), ParentTaskID: r.epic.ID.Hex(), Title: filing.Title(rd, fd),
		Description: filing.Description(rd, fd, r.filer.BaseURL), Type: taskmodel.TypeBug, Priority: taskmodel.PriorityMedium,
		Code: task.ByCode{Finding: fd.Key, FindingRound: &rd.ID}}
}

// ideaInput has no parent, so an idea never counts as a subtask.
func (r *rig) ideaInput(rd *model.Round, fd *model.Finding) *task.CreateInput {
	return &task.CreateInput{ProjectID: r.epic.ProjectID.Hex(), Title: filing.Title(rd, fd),
		Description: filing.Description(rd, fd, r.filer.BaseURL), Type: taskmodel.TypeFeature, Priority: taskmodel.PriorityMedium,
		Code:  task.ByCode{Finding: fd.Key, FindingRound: &rd.ID, Someday: true},
		Links: []taskmodel.Link{{Kind: taskmodel.LinkOther, Title: "DEMO-1", URL: "https://hub.example/t/DEMO-1", Note: "the epic whose QA round had this idea"}}}
}

// creates expects one Create of exactly in, which answers with made.
func (r *rig) creates(in *task.CreateInput, made *taskmodel.Task) *mock.Call {
	return r.tasks.EXPECT().Create(mock.Anything, in).Return(made, nil).Once()
}

// writes expects the task of each defect created and then filed, and returns the tasks.
func (r *rig) writes(rd *model.Round, found ...model.Finding) []*taskmodel.Task {
	var made []*taskmodel.Task
	for i := range found {
		t := r.subtask(found[i].Key, taskmodel.StatusTodo, 0)
		made = append(made, t)
		created := r.creates(r.defectInput(rd, &found[i]), t)
		r.settles(rd, found[i].Key, toTask(t)).NotBefore(created)
	}
	return made
}

func keys(found []model.Finding) []string {
	out := make([]string, len(found))
	for i := range found {
		out[i] = found[i].Key
	}
	return out
}
