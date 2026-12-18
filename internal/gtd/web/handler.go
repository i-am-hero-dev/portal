// Package web — handler.go serves the GTD list pages and row actions.
package web

import (
	"net/url"
	"strings"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/apps/assets/layouts"
	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/inbox"
	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/utc"
)

// Handler serves the GTD pages. Pages need a browser session; agents use
// the JSON API and MCP instead.
type Handler struct {
	gtd       *gtd.Service
	tasks     task.Service
	projects  project.Service
	inbox     *inbox.Service
	reminders reminder.Service
	log       *zap.Logger
	// live marks rows whose task has a bound agent session; nil disables it.
	live agentevent.LivenessReader
	// links lists tasks sharing a link (/all?link=); nil disables it.
	links task.LinkQueries
	// deliveries gives the delivery stage badge of rows; nil disables it.
	deliveries Deliveries
	// waiting lists agent runs waiting for the owner; nil disables it.
	waiting WaitingRuns
	// limitWarns gives the weekly-limit warnings shown in Today; nil disables it.
	limitWarns LimitWarnings
	// registry is the context registry (HERO-319); nil: counts only.
	registry ContextRegistry
	// tierViews resolves effective tiers for the "Waiting on you" block; nil
	// leaves out its tier reasons.
	tierViews TierViews
}

// New creates the handler.
func New(g *gtd.Service, tasks task.Service, projects project.Service, in *inbox.Service, rem reminder.Service, log *zap.Logger, opts ...HandlerOption) *Handler {
	h := &Handler{gtd: g, tasks: tasks, projects: projects, inbox: in, reminders: rem, log: log}
	for _, o := range opts {
		o(h)
	}
	return h
}

// builtin describes the fixed views reachable from the sidebar.
type builtin struct{ path, view, title, subtitle, empty string }

var builtins = []builtin{
	{"/today", gtd.ViewToday, "Today", "Due today or overdue, plus flagged next actions.", "Nothing due today."},
	{"/next", gtd.ViewAvailable, "Next actions", "Everything you can do right now.", "No available actions. Check the inbox or review your projects."},
	{"/flagged", gtd.ViewFlagged, "Flagged", "", "Nothing flagged."},
	{"/overdue", gtd.ViewOverdue, "Overdue", "Past their due date.", "Nothing overdue."},
	{"/forecast", gtd.ViewDueSoon, "Forecast", "Due in the next 7 days, including overdue.", "Nothing due this week."},
	{"/completed", gtd.ViewCompleted, "Completed", "Finished in the last 7 days.", "Nothing completed this week."},
	// All open tasks, available or not: the project task list is this view
	// narrowed to one project (/all?project=<id>), so it looks like /next.
	// Someday/maybe ideas (HERO-147): out of every working view, listed here
	// and in the weekly review.
	{"/someday", gtd.ViewSomeday, "Someday", "Ideas nobody committed to yet. Move one to todo to do it.", "No someday ideas."},
	{"/all", gtd.ViewAll, "All tasks", "Every open task, available or not.", "No open tasks."},
}

// RegisterRoutes registers pages and fragments on the protected group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	for _, b := range builtins {
		b := b
		r.Get(b.path, func(c fiber.Ctx) error { return h.builtinPage(c, b) })
	}
	r.Get("/gtd/sidebar", h.sidebar)
	r.Get("/inbox", h.inboxPage)
	r.Post("/inbox", h.capture)
	r.Get("/inbox/:id/process", h.processForm)
	r.Post("/inbox/:id/process", h.process)
	r.Post("/inbox/:id/add-to", h.addToTask)
	r.Get("/inbox/:id", h.inboxItem)
	r.Get("/inbox/:id/edit", h.editForm)
	r.Put("/inbox/:id", h.saveEdit)
	r.Delete("/inbox/:id", h.discard)
	r.Get("/tasks/:id/peek", h.peek)
	r.Post("/tasks/:id/checkoff", h.checkoff)
	r.Post("/tasks/:id/flag", h.flag)
	r.Post("/perspectives", h.savePerspective)
	r.Get("/perspectives/:id", h.perspectivePage)
	r.Delete("/perspectives/:id", h.deletePerspective)
	r.Get("/contexts", h.contextsPage)
	r.Post("/contexts/hold", h.contextsHold)
	h.registerContextRoutes(r)
	h.registerPanelRoutes(r)
	h.registerTagsRowRoutes(r)
	r.Get("/review", h.reviewPage)
	r.Post("/review/:id", h.markReviewed)
	r.Post("/review/someday/:id/promote", h.somedayPromote)
	r.Post("/review/check/:id/back", h.checkBack)
	r.Post("/review/someday/:id/drop", h.somedayDrop)
}

func render(c fiber.Ctx, comp templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return comp.Render(c.Context(), c)
}

// changed tells the page (sidebar) that counts may have moved.
func changed(c fiber.Ctx) { c.Set("HX-Trigger", "gtd-changed") }

func (h *Handler) builtinPage(c fiber.Ctx, b builtin) error {
	if key, ok := h.linkParam(c, b); ok {
		return h.linkPage(c, b, key)
	}
	if desk, ok := h.questionsParam(c, b); ok {
		return h.questionsPage(c, b, desk)
	}
	f := gtd.FilterFromQuery(c, b.view)
	f.Tier = c.Query("tier")
	// A project's task list ignores the focus (see gtd.Service.View); when
	// the project is outside it, the bar says so.
	var proj *projectmodel.Project
	if oid, idErr := bson.ObjectIDFromHex(f.ProjectID); idErr == nil {
		if p, getErr := h.projects.GetByID(c.Context(), oid.Hex()); getErr == nil {
			proj = p
			c.SetContext(areascope.NoteOutsideFocus(c.Context(), p.Key, p.Area))
		}
	}
	page, err := h.listPage(c, f, b.title, b.path)
	if err != nil {
		return err
	}
	page.Subtitle, page.Empty, page.CanSave = b.subtitle, b.empty, true
	// Narrowed to one project: offer "new task" there. The ID is parsed so
	// only a real hex ID reaches the URL.
	if oid, idErr := bson.ObjectIDFromHex(f.ProjectID); idErr == nil {
		page.NewTaskHref = "/tasks/new?projectID=" + oid.Hex()
		if proj != nil {
			page.ProjectID, page.ProjectKey, page.ViewTitle = oid.Hex(), proj.Key, page.Title
			page.Title = proj.Key + " · " + page.Title
		}
	}
	if b.view == gtd.ViewToday {
		if page.Forecast, err = h.forecast(c); err != nil {
			return err
		}
		if page.Metrics, err = h.todayMetrics(c, &page); err != nil {
			return err
		}
		page.Date = strings.ToLower(utc.Now().Format("Mon 2 Jan"))
		page.LimitWarnings = h.limitWarnLines(c.Context())
	}
	return render(c, ViewPageTemplate(page))
}

// sidebar renders the navigation with counts and perspectives.
func (h *Handler) sidebar(c fiber.Ctx) error {
	snap, err := h.gtd.Snapshot(c.Context())
	if err != nil {
		return err
	}
	inboxCount, err := h.inboxCount(c.Context())
	if err != nil {
		return err
	}
	review, err := h.gtd.ReviewQueue(c.Context())
	if err != nil {
		return err
	}
	// All projects, not the focused snapshot: the sidebar lists every area
	// (dimmed when another is focused) so the focus can be switched.
	allProjects, err := h.projects.List(c.Context())
	if err != nil {
		return err
	}
	focus := areascope.Focus(c.Context())
	data := layouts.SidebarData{
		Main:     layouts.MainLinks(snap.Index.Counts(), inboxCount, len(review)+snap.Index.Counts()[gtd.ViewToCheck]+len(h.waitingRuns(c.Context()))),
		Settings: layouts.SettingsLinksFor(c.Context()),
		Areas:    layouts.GroupByArea(allProjects, focus),
		Focus:    focus,
	}
	data.Main = h.withQuestions(c.Context(), data.Main)
	if len(data.Areas) == 0 {
		data.Projects = layouts.ActiveProjectLinks(allProjects)
	}
	data.Contexts, data.ContextsMore = contextLinks(snap)
	progress := map[string]layouts.Progress{}
	for id, p := range snap.Index.ProjectProgress() {
		progress[id] = layouts.Progress{Open: p.Open, Done: p.Done}
	}
	data.ApplyProgress(progress)
	persp, err := h.gtd.Perspectives(c.Context())
	if err != nil {
		return err
	}
	for _, p := range persp {
		data.Perspectives = append(data.Perspectives, layouts.NavLink{Href: "/perspectives/" + p.ID.Hex(), Label: p.Name})
	}
	// htmx sends the page URL; mark the matching link as current.
	if u, err := url.Parse(c.Get("HX-Current-URL")); err == nil {
		data.MarkActive(u.Path)
		data.MarkActiveProject(u.Path, u.Query().Get("project"))
		data.MarkActiveContext(u.Path, u.Query().Get("tag"))
	}
	if c.Query("variant") == "strip" {
		return render(c, layouts.SidebarStrip(data))
	}
	return render(c, layouts.SidebarNav(data))
}
