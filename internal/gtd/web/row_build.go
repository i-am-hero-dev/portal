// Package web — row_build.go converts a task into the data of one list row.
package web

import (
	"strings"

	"iamhero.dev/internal/gtd"
	taskmodel "iamhero.dev/internal/task/model"
	taskviews "iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/utc"
)

// rowFor converts a task for display.
func rowFor(t *taskmodel.Task, snap *gtd.Snapshot) TaskRow {
	now := utc.Now()
	r := TaskRow{
		ID: t.ID.Hex(), Key: t.Key, Title: t.Title, Type: t.Type, Status: t.WorkStatus(), OnHold: t.Status == taskmodel.StatusHold, Tags: t.Tags,
		Due: t.DueAt, Defer: t.DeferUntil, Flagged: t.Flagged,
		Done: t.Status == taskmodel.StatusDone, Repeats: t.Repeat != nil,
	}
	if t.ParentTaskID != nil {
		r.ParentID, r.Subtask = t.ParentTaskID.Hex(), true
		r.ParentKey = snap.Index.KeyOf(r.ParentID)
	}
	if p := snap.ProjectByID(t.ProjectID.Hex()); p != nil {
		r.ProjectName, r.ProjectKey = p.Name, p.Key
	}
	r.StatusLabel, r.StatusDot = taskviews.StatusLook(t, now)
	r.Score = taskmodel.ScoreAnswers(t.Scenarios, t.MachineAnswers(t.LastAnswers), t.Verdicts...)
	if !r.Done {
		r.Blockers = snap.Index.Blockers(t)
	}
	if t.Claim.ActiveAt(now) {
		r.Agent = t.Claim.ActorName
		if r.Agent == "" {
			r.Agent = t.Claim.ActorType
		}
	}
	if !r.Done && gtd.IsOverdue(t.DueAt, now) {
		r.Overdue = true
	} else if !r.Done && t.DueAt != nil && t.DueAt.Format("2006-01-02") == now.Format("2006-01-02") {
		r.DueToday = true
	}
	return r
}

// maxRowTags is how many context chips a list row shows; the rest collapse
// into a "+N" chip so a task with many tags cannot widen the Context column
// and squeeze the Title (HERO-58).
const maxRowTags = 2

// tagLabel renders a tag the way the chip shows it: "key" or "key:value".
func tagLabel(t taskmodel.TagPair) string {
	if t.Value == "" {
		return t.Key
	}
	return t.Key + ":" + t.Value
}

// tagsOverflowTitle lists the tags hidden behind the "+N" chip, for its tooltip.
func tagsOverflowTitle(tags []taskmodel.TagPair) string {
	if len(tags) <= maxRowTags {
		return ""
	}
	labels := make([]string, 0, len(tags)-maxRowTags)
	for _, t := range tags[maxRowTags:] {
		labels = append(labels, tagLabel(t))
	}
	return strings.Join(labels, ", ")
}

// actsClass widens the trailing column of a table whose rows carry review
// icons (TaskRow.Act): room for one extra icon (To check) or two (Someday)
// next to the flag. Lists without them keep the Next actions widths.
func actsClass(groups []TaskGroup) string {
	for _, g := range groups {
		for i := range g.Rows {
			switch g.Rows[i].Act {
			case "check":
				return "t-tt-act1"
			case "someday":
				return "t-tt-act2"
			}
		}
	}
	return ""
}
