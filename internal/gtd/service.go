// Package gtd — service.go loads the user's data and evaluates views.
package gtd

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"go.uber.org/zap"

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
// the projects, and builds the index for one request.
func (s *Service) Snapshot(ctx context.Context) (*Snapshot, error) {
	return s.snapshotFocused(ctx, areascope.Focus(ctx))
}

// snapshotFocused is Snapshot with an explicit focus ("" = every area).
func (s *Service) snapshotFocused(ctx context.Context, focus string) (*Snapshot, error) {
	now := utc.Now()
	tasks, err := s.tasks.WorkingSet(ctx, now.Add(-completedWindow))
	if err != nil {
		return nil, err
	}
	projects, err := s.projects.List(ctx)
	if err != nil {
		return nil, err
	}
	held, err := s.holds.OnHold(ctx)
	if err != nil {
		return nil, err
	}
	tasks, projects = focusOn(focus, tasks, projects)
	return &Snapshot{Index: NewIndex(tasks, projects, now).WithOnHold(held).WithViewer(actor.Person(ctx)), Projects: projects}, nil
}

// View evaluates a filter.
func (s *Service) View(ctx context.Context, f Filter) (*Snapshot, []*taskmodel.Task, error) {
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
	snap, err := s.snapshotFocused(ctx, focus)
	if err != nil {
		return nil, nil, err
	}
	return snap, snap.Index.Apply(f), nil
}

// ReviewQueue returns projects due for review, longest unreviewed first.
func (s *Service) ReviewQueue(ctx context.Context) ([]*projectmodel.Project, error) {
	all, err := s.projects.List(ctx)
	if err != nil {
		return nil, err
	}
	_, all = focusOn(areascope.Focus(ctx), nil, all)
	now := utc.Now()
	due := make([]*projectmodel.Project, 0)
	for _, p := range all {
		if p.ReviewDue(now) {
			due = append(due, p)
		}
	}
	sort.SliceStable(due, func(i, j int) bool { return lastReviewed(due[i]).Before(lastReviewed(due[j])) })
	return due, nil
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
