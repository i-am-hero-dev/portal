package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// gateAnswer is what one question to the gate does and answers; before runs first.
type gateAnswer struct {
	before func()
	blocks bool
	err    error
}

// epicRig is an epic with one subtask over a storage mock that keeps what is written.
type epicRig struct {
	svc       *TaskService
	epic, sub bson.ObjectID
	parent    bson.ObjectID // of the epic
	tasks     map[bson.ObjectID]taskmodel.Task
	answers   []gateAnswer // by question; the last one repeats
	asked     int
	published *mockPublisher
	// unreadable: every read of the epic fails from now on.
	unreadable bool
	// counting runs before the subtasks are counted by status.
	counting func(context.Context) error
	// writing runs before a write is kept, and may refuse it.
	writing func(context.Context, *taskmodel.Task) error
	// stored runs after a write that is kept.
	stored func(*taskmodel.Task)
}

func (r *epicRig) Blockers(ctx context.Context, _ *taskmodel.Task) ([]taskmodel.QABlocker, error) {
	a := r.answers[min(r.asked, len(r.answers)-1)]
	r.asked++
	if a.before != nil && r.asked <= len(r.answers) { // a repeated answer does it no more
		a.before()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if a.blocks {
		return []taskmodel.QABlocker{{Round: 2, Key: "lost-answer"}}, a.err
	}
	return nil, a.err
}

func (r *epicRig) status(id bson.ObjectID) string { return r.tasks[id].Status }

func (r *epicRig) change(id bson.ObjectID, edit func(*taskmodel.Task)) {
	t := r.tasks[id]
	edit(&t)
	r.tasks[id] = t
}

func newEpicRig(t *testing.T, answers ...gateAnswer) *epicRig {
	projectOID := bson.NewObjectID()
	r := &epicRig{epic: bson.NewObjectID(), sub: bson.NewObjectID(), parent: bson.NewObjectID(), answers: answers}
	r.tasks = map[bson.ObjectID]taskmodel.Task{
		r.parent: {ID: r.parent, Key: "DEMO-1", ProjectID: projectOID, Status: taskmodel.StatusInProgress},
		r.epic:   {ID: r.epic, Key: "DEMO-2", ProjectID: projectOID, Status: taskmodel.StatusReview},
		r.sub:    {ID: r.sub, Key: "DEMO-3", ProjectID: projectOID, Status: taskmodel.StatusDone, ParentTaskID: &r.epic},
	}
	store := taskmocks.NewStorage(t)
	store.EXPECT().FindByID(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c, ok := r.tasks[id]
		if r.unreadable && id == r.epic {
			return nil, errors.New("the read is lost")
		}
		if !ok {
			return nil, task.ErrTaskNotFound
		}
		return &c, nil
	}).Maybe()
	store.EXPECT().Update(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, t *taskmodel.Task) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if r.writing != nil {
			if err := r.writing(ctx, t); err != nil {
				return err
			}
		}
		r.tasks[t.ID] = *t
		if r.stored != nil {
			r.stored(t)
		}
		return nil
	}).Maybe()
	children := func(id bson.ObjectID) (out []*taskmodel.Task) {
		for _, c := range r.tasks {
			if c.ParentTaskID != nil && *c.ParentTaskID == id {
				out = append(out, &c)
			}
		}
		return out
	}
	store.EXPECT().FindByParentID(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID) ([]*taskmodel.Task, error) {
		return children(id), nil
	}).Maybe()
	store.EXPECT().CountByParentAndStatus(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID, status string) (n int64, err error) {
		if r.counting != nil {
			if err := r.counting(ctx); err != nil {
				return 0, err
			}
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		for _, c := range children(id) {
			// as the storage counts: cancelled and someday hold no parent open
			if c.Status != status && c.Status != taskmodel.StatusCancelled && c.Status != taskmodel.StatusSomeday {
				n++
			}
		}
		return n, nil
	}).Maybe()
	store.EXPECT().CountSubtasks(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, ids []bson.ObjectID) (map[string]taskmodel.SubtaskCount, error) {
		var n taskmodel.SubtaskCount
		for _, c := range children(ids[0]) {
			n.Total++
			if c.Status == taskmodel.StatusDone {
				n.Done++
			}
		}
		return map[string]taskmodel.SubtaskCount{ids[0].Hex(): n}, nil
	}).Maybe()
	r.svc, r.published = newTestService(t, store, gateProject(projectOID))
	r.svc.epicGate = r
	r.svc.SetHolds(holdsByHand(t))
	return r
}
