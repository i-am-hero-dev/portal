// Package web — review_waits.go is the "Waiting on you" block at the top of
// the review (HERO-511): tasks that stand still until a person acts, each with
// the reason. Person-only steps must stay rare, so the few there are are
// listed in one place: a task in review whose tier asks a person to close it,
// a PR the tier gates are holding, and an open question to the owner.
package web

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/markdown"
	"iamhero.dev/pkg/utc"
)

// Why a task waits on the owner; the block shows each as a chip.
const (
	WaitPersonCheck = "person check"
	WaitMergeHeld   = "merge held"
	WaitQuestion    = "question"
)

// maxWaitDetail bounds the text under a row, so a long question or a long
// hold reason cannot stretch the block.
const maxWaitDetail = 160

// OwnerWait is one row of the block: a task and everything it waits on.
type OwnerWait struct {
	TaskKey, Title string
	Items          []WaitItem
	Since          time.Time // the oldest of the items
}

// WaitItem is one reason a task waits for the owner.
type WaitItem struct {
	Reason string // one of the Wait* constants
	Detail string // what is held and what to do, one line
}

// Age is how long the row has waited, "today" or "3d".
func (w *OwnerWait) Age() string {
	d := int(utc.Now().Sub(w.Since).Hours() / 24)
	if d < 1 {
		return "today"
	}
	return fmt.Sprintf("%dd", d)
}

// AgeTitle is the date the oldest reason started, for the hover title.
func (w *OwnerWait) AgeTitle() string { return "Waiting since " + w.Since.Format("Jan 2") }

// TierViews resolves tasks' effective tiers; the tier service answers it.
type TierViews interface {
	TaskViews(ctx context.Context, tasks []*taskmodel.Task) ([]tasktier.TaskView, error)
}

// gateSwitches is the cheap per-project switch read the tier service also
// offers; when the views have it, tasks of projects with the gates off are
// dropped before any tier is resolved.
type gateSwitches interface {
	GatesOnForProject(ctx context.Context, projectID bson.ObjectID) (bool, error)
}

// gatesPrimer is the batch load of the switches the tier service offers for a
// page render: after it, GatesOnForProject costs no query.
type gatesPrimer interface {
	PrimeGates(ctx context.Context, projectIDs []bson.ObjectID) error
}

// WithTierViews enables the tier reasons of the block (person check, merge
// held). Without it the block lists only open questions.
func WithTierViews(t TierViews) HandlerOption {
	return func(h *Handler) { h.tierViews = t }
}

// ownerWaits gathers every row. Each source is decoration for the page: a
// failure is logged and that source is left out, never the whole review page.
func (h *Handler) ownerWaits(ctx context.Context, snap *gtd.Snapshot) []OwnerWait {
	return groupWaits(slices.Concat(h.tierWaits(ctx, snap), h.questionWaits(ctx)))
}

// groupWaits puts the reasons of one task in one row, so a task that waits on
// two things is not read as two tasks; rows are oldest first.
func groupWaits(rows []OwnerWait) []OwnerWait {
	byKey := map[string]int{}
	var out []OwnerWait
	for _, r := range rows {
		i, ok := byKey[r.TaskKey]
		if !ok {
			byKey[r.TaskKey] = len(out)
			out = append(out, r)
			continue
		}
		out[i].Items = append(out[i].Items, r.Items...)
		if r.Since.Before(out[i].Since) {
			out[i].Since = r.Since
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	return out
}

func one(key, title, reason, detail string, since time.Time) OwnerWait {
	return OwnerWait{TaskKey: key, Title: title, Since: since, Items: []WaitItem{{Reason: reason, Detail: detail}}}
}

// tierWaits lists tasks in progress or in review of a project with tier gates
// on that wait for a person because of their tier.
func (h *Handler) tierWaits(ctx context.Context, snap *gtd.Snapshot) []OwnerWait {
	if h.tierViews == nil {
		return nil
	}
	ctx = tasktier.WithRenderMemo(ctx)
	var cands []*taskmodel.Task
	toCheck := map[bson.ObjectID]bool{} // in review and not on hold
	for _, t := range snap.Index.Apply(gtd.Filter{View: gtd.ViewToCheck}) {
		toCheck[t.ID] = true
	}
	// A held merge waits for a person also while its task is on hold.
	for _, t := range snap.Index.Apply(gtd.Filter{View: gtd.ViewAll}) {
		if t.WorkStatus() == taskmodel.StatusInProgress || t.WorkStatus() == taskmodel.StatusReview {
			cands = append(cands, t)
		}
	}
	cands = h.onlyGated(ctx, cands)
	if len(cands) == 0 {
		return nil
	}
	views, err := h.tierViews.TaskViews(ctx, cands)
	if err != nil {
		logctx.L(ctx, h.log).Warn("tier views for the waiting block", zap.Error(err))
		return nil
	}
	var gated []*taskmodel.Task
	var rows []OwnerWait
	for i, t := range cands {
		v := &views[i]
		if !v.Gates || !v.Effective.Applies {
			continue
		}
		gated = append(gated, t)
		if toCheck[t.ID] && v.Effective.Known && v.Effective.Flags.PersonCheck {
			rows = append(rows, one(t.Key, t.Title, WaitPersonCheck,
				"Tier "+strings.Join(v.Effective.Names, ", ")+" needs a person to close it: check it, then accept or send it back.", handedAt(t)))
		}
	}
	return append(rows, h.heldMerges(ctx, gated)...)
}

// onlyGated keeps the tasks of projects whose tier gates are on, one switch
// read per project. A failed read keeps that project's tasks: the full resolve
// that follows decides, so a hiccup never hides a waiting task.
func (h *Handler) onlyGated(ctx context.Context, tasks []*taskmodel.Task) []*taskmodel.Task {
	sw, ok := h.tierViews.(gateSwitches)
	if !ok {
		return tasks
	}
	if p, ok := h.tierViews.(gatesPrimer); ok {
		ids := make([]bson.ObjectID, 0, len(tasks))
		for _, t := range tasks {
			ids = append(ids, t.ProjectID)
		}
		if err := p.PrimeGates(ctx, ids); err != nil {
			logctx.L(ctx, h.log).Warn("prime tier switches for the waiting block", zap.Error(err))
		}
	}
	on := map[bson.ObjectID]bool{}
	out := tasks[:0:0]
	for _, t := range tasks {
		v, seen := on[t.ProjectID]
		if !seen {
			var err error
			if v, err = sw.GatesOnForProject(ctx, t.ProjectID); err != nil {
				logctx.L(ctx, h.log).Warn("tier gates switch for the waiting block", zap.Error(err))
				v = true
			}
			on[t.ProjectID] = v
		}
		if v {
			out = append(out, t)
		}
	}
	return out
}

// questionWaits lists tasks with a question open for the owner.
func (h *Handler) questionWaits(ctx context.Context) []OwnerWait {
	desk, ok := h.tasks.(task.QuestionDesk)
	if !ok {
		return nil
	}
	tasks, err := desk.ListOpenQuestions(ctx)
	if err != nil {
		logctx.L(ctx, h.log).Warn("open questions for the waiting block", zap.Error(err))
		return nil
	}
	var rows []OwnerWait
	for _, t := range tasks {
		for i := range t.Questions {
			q := &t.Questions[i]
			if !q.WaitsForOwner() || t.SetAside(q) {
				continue
			}
			rows = append(rows, one(t.Key, t.Title, WaitQuestion, "Asks: "+clip(markdown.PlainText(q.Text)), q.AskedAt))
			break // one row per task: the task page lists all of its questions
		}
	}
	return rows
}

// clip cuts text to one line of at most maxWaitDetail runes.
func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= maxWaitDetail {
		return s
	}
	return string(r[:maxWaitDetail-1]) + "…"
}
