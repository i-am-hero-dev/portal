// Package gtd — service.go loads the user's data and evaluates views.
package gtd

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Snapshot is one evaluation: the index plus the projects for display.
type Snapshot struct {
	Index    *Index
	Projects []*projectmodel.Project
}

// ProjectByID returns a project of the snapshot (nil when unknown).
func (s *Snapshot) ProjectByID(id string) *projectmodel.Project { return s.Index.projects[id] }

// Service evaluates GTD views and stores custom perspectives.
type Service struct {
	tasks        task.Service
	projects     project.Service
	perspectives Storage
	holds        TagHoldStorage
	log          *zap.Logger
}

// New creates the service; all arguments are required.
func New(tasks task.Service, projects project.Service, perspectives Storage, holds TagHoldStorage, log *zap.Logger) (*Service, error) {
	if tasks == nil || projects == nil || perspectives == nil || holds == nil || log == nil {
		return nil, errors.New("gtd: tasks, projects, perspectives, holds and log are required")
	}
	return &Service{tasks: tasks, projects: projects, perspectives: perspectives, holds: holds, log: log}, nil
}

// Snapshot loads the working set (open + completed in the last week) and
// the projects, and builds the index for one request. Its tasks place, count
// and name each other; they carry no long texts (see listRead).
func (s *Service) Snapshot(ctx context.Context) (*Snapshot, error) {
	return s.snapshotFocused(ctx, areascope.Focus(ctx), s.listRead(taskmodel.ListNeeds{}))
}

// listRead reads the tasks without long texts and histories, which are most of
// the cost of a page.
func (s *Service) listRead(need taskmodel.ListNeeds) loadTasks {
	light, ok := s.tasks.(task.ListWorkingSet)
	if !ok {
		return s.tasks.WorkingSet
	}
	return func(ctx context.Context, doneSince time.Time) ([]*taskmodel.Task, error) {
		return light.WorkingSetForLists(ctx, doneSince, need)
	}
}

type loadTasks func(ctx context.Context, doneSince time.Time) ([]*taskmodel.Task, error)

// snapshotFocused is Snapshot with an explicit focus ("" = every area) and
// read of the tasks.
func (s *Service) snapshotFocused(ctx context.Context, focus string, load loadTasks) (*Snapshot, error) {
	now := utc.Now()
	var (
		tasks    []*taskmodel.Task
		projects []*projectmodel.Project
		held     []string
	)
	// Three independent reads: at the same time, not one after another.
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) {
		tasks, err = load(gctx, now.Add(-CompletedWindow))
		return err
	})
	g.Go(func() (err error) {
		projects, err = s.projects.List(gctx)
		return err
	})
	g.Go(func() (err error) {
		held, err = s.holds.OnHold(gctx)
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}
	tasks, projects = focusOn(focus, tasks, projects)
	return &Snapshot{Index: NewIndex(tasks, projects, now).WithOnHold(held).WithViewer(actor.Person(ctx)), Projects: projects}, nil
}

// SidebarData is what the navigation needs: the index built from the slim
// working set (no description, history or scenarios decoded), the projects
// of every area (loaded once, in or out of the focus), and the projects due
// for review under the focus.
type SidebarData struct {
	Snapshot *Snapshot
	All      []*projectmodel.Project
	Review   []*projectmodel.Project
}

// Sidebar loads the data of the navigation with one projects read and one
// projected task read. Counts taken from it equal those of
// Snapshot, because the projection holds every field the views read.
func (s *Service) Sidebar(ctx context.Context) (*SidebarData, error) {
	now := utc.Now()
	load := s.tasks.WorkingSet
	if slim, ok := s.tasks.(task.SlimWorkingSet); ok {
		load = slim.WorkingSetSlim
	}
	tasks, err := load(ctx, now.Add(-CompletedWindow))
	if err != nil {
		return nil, err
	}
	all, err := s.projects.List(ctx)
	if err != nil {
		return nil, err
	}
	held, err := s.holds.OnHold(ctx)
	if err != nil {
		return nil, err
	}
	focus := areascope.Focus(ctx)
	inFocus, focused := focusOn(focus, tasks, all)
	snap := &Snapshot{Index: NewIndex(inFocus, focused, now).WithOnHold(held).WithViewer(actor.Person(ctx)), Projects: focused}
	return &SidebarData{Snapshot: snap, All: all, Review: reviewDue(focused, now)}, nil
}

// reviewDue is the projects due for review, longest unreviewed first.
func reviewDue(projects []*projectmodel.Project, now time.Time) []*projectmodel.Project {
	due := make([]*projectmodel.Project, 0)
	for _, p := range projects {
		if p.ReviewDue(now) {
			due = append(due, p)
		}
	}
	sort.SliceStable(due, func(i, j int) bool { return lastReviewed(due[i]).Before(lastReviewed(due[j])) })
	return due
}

// View evaluates a filter. The tasks are complete.
func (s *Service) View(ctx context.Context, f Filter) (*Snapshot, []*taskmodel.Task, error) {
	return s.viewWith(ctx, f, s.tasks.WorkingSet)
}

// ListView is View for a page that shows the tasks as rows: long texts and
// histories are left out, except the description when a search looks in it.
func (s *Service) ListView(ctx context.Context, f Filter) (*Snapshot, []*taskmodel.Task, error) {
	return s.viewWith(ctx, f, s.listRead(taskmodel.ListNeeds{ClosedRows: f.View == ViewCompleted, Description: f.Search != ""}))
}

func (s *Service) viewWith(ctx context.Context, f Filter, load loadTasks) (*Snapshot, []*taskmodel.Task, error) {
	if !IsValidView(f.View) {
		return nil, nil, errx.Validation("unknown view: " + f.View)
	}
	// A list narrowed to one project is that project's page: the owner
	// opened the project on purpose, so the focus (a filter for the GTD
	// views) must not hide its tasks.
	focus := areascope.Focus(ctx)
	if f.ProjectID != "" {
		focus = ""
	}
	snap, err := s.snapshotFocused(ctx, focus, load)
	if err != nil {
		return nil, nil, err
	}
	return snap, snap.Index.Apply(f), nil
}

// Review is what the review page shows: the tasks as rows (see ListView) and the
// projects due for review, from one read of the projects.
func (s *Service) Review(ctx context.Context) (*Snapshot, []*projectmodel.Project, error) {
	snap, _, err := s.ListView(ctx, Filter{View: ViewAll})
	if err != nil {
		return nil, nil, err
	}
	return snap, reviewDue(snap.Projects, utc.Now()), nil
}

// ReviewQueue returns projects due for review, longest unreviewed first.
func (s *Service) ReviewQueue(ctx context.Context) ([]*projectmodel.Project, error) {
	all, err := s.projects.List(ctx)
	if err != nil {
		return nil, err
	}
	_, all = focusOn(areascope.Focus(ctx), nil, all)
	return reviewDue(all, utc.Now()), nil
}

// lastReviewed is the review reference time: last review, else creation.
func lastReviewed(p *projectmodel.Project) time.Time {
	if p.LastReviewedAt != nil {
		return *p.LastReviewedAt
	}
	return p.CreatedAt
}

// SortedTags returns the contexts list: every tag with its available
// count, depth and hold state. Children sort right under their parent:
// the separator is compared as "\x00", lower than any key character, so
// "errands/hardware" lands before "errands-x" (plain "/" would not).
func (idx *Index) SortedTags() []TagCount {
	counts := idx.TagCounts()
	out := make([]TagCount, 0, len(counts))
	for k, v := range counts {
		out = append(out, TagCount{
			Key: k, Available: v,
			Depth:      strings.Count(k, taskmodel.TagSeparator),
			OnHold:     idx.onHold[k],
			ParentHeld: !idx.onHold[k] && idx.tagOnHold(k),
		})
	}
	sortKey := func(k string) string { return strings.ReplaceAll(k, taskmodel.TagSeparator, "\x00") }
	sort.Slice(out, func(i, j int) bool { return sortKey(out[i].Key) < sortKey(out[j].Key) })
	return out
}

// TagCount is one row of the contexts list.
type TagCount struct {
	Key       string `json:"key"`
	Available int    `json:"available"`
	// Depth is the nesting level: 0 for "errands", 1 for "errands/hardware".
	Depth int `json:"depth"`
	// OnHold is true when this tag itself is paused.
	OnHold bool `json:"onHold"`
	// ParentHeld is true when an ancestor is paused (so this one is too).
	ParentHeld bool `json:"parentHeld"`
}
