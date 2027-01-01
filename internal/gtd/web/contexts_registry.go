// Package web — contexts_registry.go: the owner's side of the context
// registry on /contexts (HERO-319 step 5): each context shows its
// description, and the owner can rewrite it, merge a context into another
// and delete one that no task uses.
package web

import (
	"context"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/gtd"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// ContextRegistry is the part of contexts.Service the page uses.
type ContextRegistry interface {
	List(ctx context.Context) ([]contexts.Context, error)
	Redescribe(ctx context.Context, name, description string) (*contexts.Context, error)
	Merge(ctx context.Context, tenantID, from, into string) (int64, error)
	Delete(ctx context.Context, name string) error
	Uses(ctx context.Context) (map[string]int64, error)
}

var _ ContextRegistry = (*contexts.Service)(nil)

// WithContexts gives the page the registry; without it /contexts shows the
// counts only, as before.
func WithContexts(r ContextRegistry) HandlerOption {
	return func(h *Handler) { h.registry = r }
}

// CtxItem is one row of the contexts panel: the counts of the tag on open
// tasks plus what the registry knows about it.
type CtxItem struct {
	gtd.ContextRow
	Description      string
	NeedsDescription bool
	Unchecked        bool
	// Registered: the context is in the registry, so it can be edited.
	Registered bool
	// Others are the registered contexts it can be merged into.
	Others []string
	// Uses counts the tasks carrying it, open or finished: Delete is
	// offered only at zero, the rule the service enforces.
	Uses int64
}

// contextItems joins the tags in use with the registry. A registered
// context no open task uses still gets a row (0 now, 0 open) in name order.
func contextItems(rows []gtd.ContextRow, reg []contexts.Context, uses map[string]int64) []CtxItem {
	byName := make(map[string]*contexts.Context, len(reg))
	names := make([]string, 0, len(reg))
	for i := range reg {
		byName[reg[i].Name] = &reg[i]
		names = append(names, reg[i].Name)
	}
	sort.Strings(names)
	seen := map[string]bool{}
	out := make([]CtxItem, 0, len(rows)+len(reg))
	add := func(r gtd.ContextRow) {
		it := CtxItem{ContextRow: r, Uses: uses[r.Key]}
		if c := byName[r.Key]; c != nil {
			it.Description, it.NeedsDescription, it.Unchecked, it.Registered = c.Description, c.NeedsDescription, c.Unchecked, true
			for _, n := range names {
				if n != r.Key {
					it.Others = append(it.Others, n)
				}
			}
		}
		seen[r.Key] = true
		out = append(out, it)
	}
	for _, r := range rows {
		add(r)
	}
	extra := false
	for _, n := range names {
		if !seen[n] {
			add(gtd.ContextRow{TagCount: gtd.TagCount{Key: n, Depth: strings.Count(n, taskmodel.TagSeparator)}})
			extra = true
		}
	}
	if extra { // keep children under their parents, as PlainContexts does
		sort.SliceStable(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	}
	return out
}

// registryItems loads the registry for the page; nil registry = none.
func (h *Handler) registryItems(ctx context.Context, rows []gtd.ContextRow) ([]CtxItem, error) {
	var reg []contexts.Context
	var uses map[string]int64
	if h.registry != nil {
		var err error
		if reg, err = h.registry.List(ctx); err != nil {
			return nil, err
		}
		if uses, err = h.registry.Uses(ctx); err != nil {
			return nil, err
		}
	}
	return contextItems(rows, reg, uses), nil
}

// contextsDescribe handles POST /contexts/describe (name, description).
func (h *Handler) contextsDescribe(c fiber.Ctx) error {
	name := c.FormValue("name")
	if _, err := h.registry.Redescribe(c.Context(), name, c.FormValue("description")); err != nil {
		return err
	}
	done(c, editID(name)+"-s", "saved "+name)
	return h.contextsPage(c)
}

// contextsMerge handles POST /contexts/merge (from, into).
func (h *Handler) contextsMerge(c fiber.Ctx) error {
	from, into := c.FormValue("from"), c.FormValue("into")
	n, err := h.registry.Merge(c.Context(), tenant.MustGet(c.Context()), from, into)
	if err != nil {
		return err
	}
	done(c, editID(into)+"-s", "merged "+from+" into "+into+" · "+usesText(n)+" moved")
	return h.contextsPage(c)
}

// contextsDelete handles POST /contexts/delete (name).
func (h *Handler) contextsDelete(c fiber.Ctx) error {
	name := c.FormValue("name")
	if err := h.registry.Delete(c.Context(), name); err != nil {
		return err
	}
	done(c, "contexts-h", "deleted "+name)
	return h.contextsPage(c)
}

// registerContextRoutes adds the registry edits when there is a registry.
func (h *Handler) registerContextRoutes(r fiber.Router) {
	if h.registry == nil {
		return
	}
	r.Post("/contexts/describe", h.contextsDescribe)
	r.Post("/contexts/merge", h.contextsMerge)
	r.Post("/contexts/delete", h.contextsDelete)
}

// editID is the id of a context's edit disclosure; "/" of nested contexts
// is not valid in a CSS selector, like holdID.
func editID(key string) string { return "ctx-edit-" + strings.ReplaceAll(key, taskmodel.TagSeparator, "--") }
