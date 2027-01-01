package web

import (
	"context"
	"encoding/json"

	"go.uber.org/zap"

	"iamhero.dev/internal/apps/assets/layouts"
	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// NavCounts are the numbers on the sidebar badges. The page gets them as
// JSON in a "counts" event on /events/stream and writes each into the badge
// whose data-count names it.
type NavCounts struct {
	Inbox     int `json:"inbox"`
	Questions int `json:"questions"`
	Next      int `json:"next"`
	Today     int `json:"today"`
	Flagged   int `json:"flagged"`
	Overdue   int `json:"overdue"`
	Review    int `json:"review"`
	Hold      int `json:"hold"`
	// Contexts is the available count of each context listed in the
	// sidebar; Projects the numbers of each project row. Shape fingerprints
	// the rows (see layouts.SidebarData.Shape).
	Contexts     map[string]int                   `json:"contexts"`
	ContextOrder []string                         `json:"contextOrder"`
	Projects     map[string]layouts.ProjectCounts `json:"projects"`
	Shape        string                           `json:"shape"`
	// At is when the numbers were taken (Unix ms, before the data was read).
	// The sidebar HTML carries the same kind of stamp, so the page keeps the
	// newer of a push and a fetched sidebar.
	At int64 `json:"at"`
}

// navCounts derives the badges from already loaded sidebar data plus the
// inbox, the open questions and the runs waiting for the owner.
func (h *Handler) navCounts(ctx context.Context, sd *gtd.SidebarData) (NavCounts, error) {
	c := sd.Snapshot.Index.Counts()
	inbox, err := h.inboxCount(ctx)
	if err != nil {
		return NavCounts{}, err
	}
	n := NavCounts{
		Inbox:   inbox,
		Next:    c[gtd.ViewAvailable],
		Today:   c[gtd.ViewToday],
		Flagged: c[gtd.ViewFlagged],
		Overdue: c[gtd.ViewOverdue],
		Review:  len(sd.Review) + c[gtd.ViewToCheck] + len(h.waitingRuns(ctx)),
		Hold:    c[gtd.ViewHold],
	}
	if desk, ok := h.tasks.(task.QuestionDesk); ok {
		if n.Questions, err = desk.CountOpenQuestions(ctx); err != nil {
			logctx.L(ctx, h.log).Warn("count open questions", zap.Error(err))
			n.Questions = 0
		}
	}
	return n, nil
}

// CountsJSON computes the badges of the session in ctx and returns them as
// the data of a "counts" event, plus the last and the next moment a count
// changes by itself (see gtd.Index.NextBoundary). The live stream calls it after
// a change and at that next moment.
func (h *Handler) CountsJSON(ctx context.Context) (live.Counts, error) {
	at := utc.Now().UnixMilli()
	sd, err := h.gtd.Sidebar(ctx)
	if err != nil {
		return live.Counts{}, err
	}
	n, err := h.navCounts(ctx, sd)
	if err != nil {
		return live.Counts{}, err
	}
	data := h.navData(ctx, sd, &n)
	n.Contexts, n.ContextOrder = data.ContextCounts(), data.ContextOrder()
	n.Projects, n.Shape, n.At = data.ProjectCountsByID(), data.Shape(), at
	b, err := json.Marshal(n)
	idx := sd.Snapshot.Index
	return live.Counts{Data: string(b), Passed: idx.LastBoundary(), Next: idx.NextBoundary()}, err
}
