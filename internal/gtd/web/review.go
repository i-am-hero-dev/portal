// Package web — review.go serves the contexts list and the weekly review.
package web

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/gtd"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// ReviewRow is one project in the review queue.
type ReviewRow struct {
	ID, Name, Key, Area, Type, Status, LastReviewed string
	Available                                       int
}

func (h *Handler) contextsPage(c fiber.Ctx) error {
	snap, err := h.gtd.Snapshot(c.Context())
	if err != nil {
		return err
	}
	values := snap.Index.TagValues()
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	items, err := h.registryItems(c.Context(), snap.Index.PlainContexts())
	if err != nil {
		return err
	}
	return render(c, ContextsPage(items, keys, values))
}

// contextsHold handles POST /contexts/hold (form: key, hold=1|0) and
// redraws the page so the pause state and counts are current.
func (h *Handler) contextsHold(c fiber.Ctx) error {
	if err := h.gtd.SetTagHold(c.Context(), c.FormValue("key"), c.FormValue("hold") == "1"); err != nil {
		return err
	}
	c.Set("HX-Trigger", "gtd-changed")
	return h.contextsPage(c)
}

func (h *Handler) reviewPage(c fiber.Ctx) error {
	ctx := c.Context()
	snap, queue, err := h.gtd.Review(ctx)
	if err != nil {
		return err
	}
	rows := make([]ReviewRow, 0, len(queue))
	for _, p := range queue {
		rows = append(rows, reviewRow(p, len(snap.Index.Apply(gtd.Filter{View: gtd.ViewAvailable, ProjectID: p.ID.Hex()}))))
	}
	var (
		wg             sync.WaitGroup
		waits          []OwnerWait
		runs           []WaitingRun
		check, someday ReviewTasks
	)
	// Independent reads: at the same time, not one after another.
	wg.Go(func() { waits = h.ownerWaits(ctx, snap) })
	wg.Go(func() { runs = h.waitingRuns(ctx) })
	wg.Go(func() { check, someday = h.reviewBlocks(ctx, snap) })
	wg.Wait()
	return render(c, ReviewPage(waits, check, runs, rows, someday))
}

func reviewRow(p *projectmodel.Project, available int) ReviewRow {
	last := "never"
	if p.LastReviewedAt != nil {
		last = p.LastReviewedAt.Format("Jan 2")
	}
	return ReviewRow{
		ID: p.ID.Hex(), Name: p.Name, Key: p.Key, Area: p.Area,
		Type: p.EffectiveType(), Status: p.EffectiveStatus(), LastReviewed: last, Available: available,
	}
}

// markReviewed stamps the project and removes its row from the queue.
func (h *Handler) markReviewed(c fiber.Ctx) error {
	if _, err := h.projects.MarkReviewed(c.Context(), c.Params("id")); err != nil {
		return err
	}
	changed(c)
	return c.SendString("")
}

// contextIndent indents a nested tag row by its depth (1.25rem a level),
// capped at three levels so deep rows stay usable on a phone.
func contextIndent(depth int) templ.SafeCSS {
	return templ.SafeCSS(fmt.Sprintf("margin-left:%.2frem", 1.25*float64(min(depth, 3))))
}

// holdID is the pause button's id, the same in both states: htmx keeps
// focus on the element with that id across the swap, so a keyboard user
// stays on the row after PAUSE/RESUME (HERO-318). "/" of nested keys
// becomes "--" to keep the id selector-safe.
func holdID(key string) string { return "hold-" + strings.ReplaceAll(key, taskmodel.TagSeparator, "--") }

// contextLabel shows only the last level of a nested key; the indent
// already shows the parent ("errands/hardware" -> "hardware").
func contextLabel(key string) string {
	if i := strings.LastIndex(key, taskmodel.TagSeparator); i >= 0 {
		return key[i+1:]
	}
	return key
}

// contextParent is everything before the last level ("a/b/c" -> "a/b"),
// read out to screen readers before the indented child label.
func contextParent(key string) string {
	if i := strings.LastIndex(key, taskmodel.TagSeparator); i >= 0 {
		return key[:i]
	}
	return ""
}
