package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// The named tasks are looked up and stored by their keys; none of them is touched.
func TestMCP_ReportCoveredBy(t *testing.T) {
	r := newRig(t)
	r.work.Status = taskmodel.StatusReview
	done, open := r.newTask("WORK-2", "the import"), r.newTask("WORK-3", "the export")
	done.Status = taskmodel.StatusDone
	held := r.newTask("WORK-4", "the page")
	held.Status, held.HeldFrom = taskmodel.StatusHold, taskmodel.StatusInProgress
	r.has(done, open, held)
	r.tasks.Service.EXPECT().GetByKey(mock.Anything, "https://iamhero.dev/t/WORK-2").Return(done, nil).Once()
	r.tasks.HandOvers.EXPECT().HandedOver(mock.Anything, r.work.ID).Return(nil).Once()
	var got *taskmodel.Report
	r.reports(&got)
	r.serve().must("report_progress", handOverArgs(map[string]any{"no_code": true, "covered_by": []map[string]any{
		{"task_key": "https://iamhero.dev/t/WORK-2", "what": " <b>import</b> ", "evidence": "commit a1b2c3d"},
		{"task_key": "WORK-3", "what": "the export"},
		{"task_key": "WORK-4", "what": "the page"},
	}}))
	assert.Equal(t, []taskmodel.CoveredBy{
		{TaskKey: "WORK-2", What: "<b>import</b>", Evidence: "commit a1b2c3d"}, {TaskKey: "WORK-3", What: "the export"}, {TaskKey: "WORK-4", What: "the page"},
	}, got.CoveredBy)
}

// One entry that cannot cover the work refuses the whole report, before anything is stored.
func TestMCP_ReportCoveredByRefused(t *testing.T) {
	r := newRig(t)
	foreign, gone, done := r.newTask("HOME-1", "home"), r.newTask("WORK-2", "gone"), r.newTask("WORK-3", "the import")
	foreign.ProjectID, gone.Status, done.Status = bson.NewObjectID(), taskmodel.StatusCancelled, taskmodel.StatusDone
	r.has(foreign, gone, done, r.newTask("WORK-4", "the export"))
	r.hasNot("NOPE-1")
	r.tasks.Service.EXPECT().GetByKey(mock.Anything, "https://iamhero.dev/t/WORK-1").Return(r.work, nil).Maybe()
	r.tasks.Service.EXPECT().GetByKey(mock.Anything, r.work.ID.Hex()).Return(r.work, nil).Maybe()
	r.serve()
	good := map[string]any{"task_key": "WORK-4", "what": "the export"}
	entry := func(key, what, evidence string) map[string]any {
		return map[string]any{"task_key": key, "what": what, "evidence": evidence}
	}
	for name, c := range map[string]struct {
		bad   map[string]any
		alter map[string]any
		why   string
	}{
		"itself":                {bad: entry("WORK-1", "w", "e"), why: "itself"},
		"itself by its link":    {bad: entry("https://iamhero.dev/t/WORK-1", "w", "e"), why: "itself"},
		"itself by its id":      {bad: entry(r.work.ID.Hex(), "w", "e"), why: "itself"},
		"another project":       {bad: entry("HOME-1", "w", "e"), why: "another project"},
		"no task the token has": {bad: entry("NOPE-1", "w", "e"), why: "not found"},
		"cancelled":             {bad: entry("WORK-2", "w", "e"), why: "cancelled"},
		"blank what":            {bad: entry("WORK-3", " \n ", "e"), why: "what is required"},
		"done without evidence": {bad: entry("WORK-3", "w", ""), why: "evidence"},
		"done, blank evidence":  {bad: entry("WORK-3", "w", " \t"), why: "evidence"},
		"no state":              {bad: good, alter: map[string]any{"state": nil}, why: "ready_for_review"},
		"working":               {bad: good, alter: map[string]any{"state": "working"}, why: "ready_for_review"},
		"blocked":               {bad: good, alter: map[string]any{"state": "blocked"}, why: "ready_for_review"},
		"no_code missing":       {bad: good, alter: map[string]any{"no_code": nil}, why: "no_code"},
		"no_code false":         {bad: good, alter: map[string]any{"no_code": false}, why: "no_code"},
	} {
		args := handOverArgs(map[string]any{"no_code": true, "covered_by": []map[string]any{good, c.bad}})
		for k, v := range c.alter {
			if args[k] = v; v == nil {
				delete(args, k)
			}
		}
		assert.Contains(t, r.refused("report_progress", args), c.why, name)
	}
}
