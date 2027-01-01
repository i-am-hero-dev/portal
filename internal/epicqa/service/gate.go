package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/areascope"
)

var _ tasksvc.EpicGate = (*Gate)(nil)

// Records reads what became of the findings of an epic, each with its round.
type Records interface {
	Records(ctx context.Context, epicID bson.ObjectID) ([]model.Record, error)
}

// DefectTasks reads the tasks that are not deleted, in one query.
type DefectTasks interface {
	FindByIDsScoped(ctx context.Context, ids []bson.ObjectID) ([]*taskmodel.Task, error)
}

// Gate looks up which findings block an epic. It writes nothing. Both fields are required.
type Gate struct {
	Records Records
	Tasks   DefectTasks
}

// Blockers implements tasksvc.EpicGate. A stale and a not_run round have no records, so
// they block nothing and clear nothing.
func (g *Gate) Blockers(ctx context.Context, epic *taskmodel.Task) ([]taskmodel.QABlocker, error) {
	records, err := g.Records.Records(ctx, epic.ID)
	if err != nil {
		return nil, fmt.Errorf("read the findings of the epic: %w", err)
	}
	open, err := g.openTasks(ctx, records)
	if err != nil {
		return nil, err
	}
	var out []taskmodel.QABlocker
	for i := range records {
		if blocks(&records[i], epic, open) {
			out = append(out, taskmodel.QABlocker{Round: records[i].Round, RoundID: records[i].RoundID, Key: records[i].Key})
		}
	}
	return out, nil
}

// openTasks are the tasks of the filed defects that are not closed; a deleted one is not
// among them. A parked task is open: an agent can park it.
func (g *Gate) openTasks(ctx context.Context, records []model.Record) (map[bson.ObjectID]bool, error) {
	var ids []bson.ObjectID
	for i := range records {
		if r := &records[i]; r.Kind == model.KindDefect && r.State == model.FilingFiled && r.TaskID != nil {
			ids = append(ids, *r.TaskID)
		}
	}
	open := map[bson.ObjectID]bool{}
	if len(ids) == 0 {
		return open, nil
	}
	// Without the area scope: a task moved out of a token's areas would read as deleted.
	tasks, err := g.Tasks.FindByIDsScoped(areascope.With(ctx, nil), ids)
	if err != nil {
		return nil, fmt.Errorf("read the tasks of the defects: %w", err)
	}
	for _, t := range tasks {
		open[t.ID] = !taskmodel.IsClosed(t.Status)
	}
	return open, nil
}

// blocks is the rule of one record: only a defect and a gap ever block.
func blocks(r *model.Record, epic *taskmodel.Task, open map[bson.ObjectID]bool) bool {
	switch {
	case r.Kind != model.KindDefect && r.Kind != model.KindGap, r.State == model.FilingCancelled:
		return false
	case r.State == model.FilingPending:
		return true
	case r.Kind == model.KindGap:
		return !model.Decided(epic, r.Key)
	}
	// A filed defect always names its task; a record that does not clears nothing.
	return r.TaskID == nil || open[*r.TaskID]
}
