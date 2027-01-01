// Package web — progress_counts.go adds exact progress counters to list
// pages: "1/3" next to a parent task and "step 2 of 5" on the header of a
// sequential project (see docs/mockups/terminal.html).
//
// The numbers come from a count query, not from the snapshot: the snapshot
// only holds tasks finished in the last week, so counting from it would show
// an old finished subtask as missing.
package web

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/gtd"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// addSubtaskCounts fills SubDone/SubTotal of every row that has subtasks.
// Progress is decoration: on a failed count the list still renders, without
// counters, and the error is logged.
func (h *Handler) addSubtaskCounts(ctx context.Context, rows []TaskRow) {
	if len(rows) == 0 {
		return
	}
	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = rows[i].ID
	}
	counts, err := h.tasks.SubtaskCounts(ctx, ids)
	if err != nil {
		logctx.L(ctx, h.log).Warn("count subtasks for list rows", zap.Error(err))
		return
	}
	for i := range rows {
		if c, ok := counts[rows[i].ID]; ok {
			rows[i].SubDone, rows[i].SubTotal = c.Done, c.Total
		}
	}
}

// addProjectSteps fills StepDone/StepTotal on groups of sequential projects.
func (h *Handler) addProjectSteps(ctx context.Context, groups []TaskGroup) {
	ids := make([]string, 0, len(groups))
	for _, g := range groups {
		if g.Sequential {
			ids = append(ids, g.ProjectID)
		}
	}
	setProjectSteps(groups, h.projectSteps(ctx, ids))
}

// sequentialOf are the sequential projects of the tasks: those whose group shows steps.
func sequentialOf(tasks []*taskmodel.Task, snap *gtd.Snapshot) []string {
	listed := map[bson.ObjectID]bool{}
	for _, t := range tasks {
		listed[t.ProjectID] = true
	}
	var ids []string
	for _, p := range projectsOf(snap) {
		if listed[p.ID] && p.EffectiveType() == projectmodel.TypeSequential {
			ids = append(ids, p.ID.Hex())
		}
	}
	return ids
}

// projectSteps counts the steps of the projects; nil when that failed.
func (h *Handler) projectSteps(ctx context.Context, ids []string) map[string]taskmodel.SubtaskCount {
	if len(ids) == 0 {
		return nil
	}
	counts, err := h.tasks.ProjectStepCounts(ctx, ids)
	if err != nil {
		logctx.L(ctx, h.log).Warn("count project steps for list groups", zap.Error(err))
		return nil
	}
	return counts
}

func setProjectSteps(groups []TaskGroup, counts map[string]taskmodel.SubtaskCount) {
	for i := range groups {
		if c, ok := counts[groups[i].ProjectID]; ok && groups[i].Sequential {
			groups[i].StepDone, groups[i].StepTotal = c.Done, c.Total
		}
	}
}
