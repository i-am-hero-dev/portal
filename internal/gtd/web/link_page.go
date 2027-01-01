// Package web — link_page.go is the "tasks sharing this link" list: the
// All tasks page narrowed by ?link=<key>. Unlike the other views it is not
// computed from the open-task working set, because a meeting's tasks are
// worth seeing when finished too (they show dimmed).
package web

import (
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v3"
	"golang.org/x/sync/errgroup"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// WithLinkQueries enables /all?link=<key>. Without it the parameter is
// ignored and /all lists every open task.
func WithLinkQueries(q task.LinkQueries) HandlerOption {
	return func(h *Handler) { h.links = q }
}

// linkPage renders the tasks that have a link with the given key. A bad key
// (too long, wrong scheme) is a 422 with a message, never an empty list that
// looks like "nobody shares it".
func (h *Handler) linkPage(c fiber.Ctx, b builtin, key string) error {
	if err := taskmodel.ValidateLinkKey(key); err != nil {
		return err
	}
	var (
		tasks []*taskmodel.Task
		snap  *gtd.Snapshot
	)
	g, ctx := errgroup.WithContext(c.Context())
	g.Go(func() (err error) {
		tasks, err = h.links.ListByLink(ctx, key)
		return err
	})
	g.Go(func() (err error) {
		snap, err = h.gtd.Snapshot(ctx)
		return err
	})
	if err := g.Wait(); err != nil {
		return err
	}
	rows := h.taskRows(c.Context(), tasks, snap)
	p := ViewPage{
		Title: "Tasks sharing a link", Path: b.path, View: b.view, Count: len(rows), LinkKey: key,
		Subtitle: "Open and done tasks with this link, newest first.",
		Empty:    "No task has this link.",
		Hidden:   map[string]string{"link": key},
		Chips: []FilterChip{{
			// t-chip-x draws the " ×" after the clipped label, so it never gets cut.
			Label: "link: " + linkChipLabel(tasks, key), Href: b.path, Class: "t-s-ink t-trunc t-chip-x", Active: true,
		}},
	}
	// No project step progress here: "step 2 of 7" counts the whole project,
	// not the tasks sharing the link, and only crowds the group header.
	p.Groups = groupByProject(rows, snap)
	return render(c, ViewPageTemplate(p))
}

// linkChipLabel names the link in the chip: the first title found on a task
// with that key, else the host of its URL.
func linkChipLabel(tasks []*taskmodel.Task, key string) string {
	label := ""
	for _, t := range tasks {
		for _, l := range t.Links {
			if l.Key != key {
				continue
			}
			if l.Title != "" {
				return shortLabel(l.Title)
			}
			if label == "" {
				label = taskmodel.LinkLabel(l)
			}
		}
	}
	if label == "" {
		label = hostOf(key)
	}
	return shortLabel(label)
}

// hostOf is the display fallback when no task row carries the link any more.
func hostOf(key string) string {
	if u, err := url.Parse(key); err == nil && u.Host != "" {
		return u.Host
	}
	return key
}

// shortLabel trims a label; the chip (.t-trunc) clips it with CSS.
func shortLabel(s string) string { return strings.TrimSpace(s) }

// linkParam returns the ?link= value when the page should use the link list.
func (h *Handler) linkParam(c fiber.Ctx, b builtin) (string, bool) {
	if h.links == nil || b.view != gtd.ViewAll {
		return "", false
	}
	k := c.Query("link")
	return k, k != ""
}
