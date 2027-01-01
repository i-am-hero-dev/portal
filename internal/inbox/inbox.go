// Package inbox implements the GTD inbox: capture anything fast, decide later.
//
// An inbox item is a thought (internal/thought) that has not been processed.
// Capture needs no project; processing turns the item into a task in a
// project (with dates, flag and tags) and marks the thought crystallized,
// so the item leaves the inbox but keeps a link to the task it became.
// Items come from the web UI, chat, the JSON API, MCP agents and webhooks.
package inbox

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/thought"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// maxTitleLen mirrors the task title limit; longer captures keep the full
// text in the task description.
const maxTitleLen = 200

// ProcessInput turns an inbox item into a task.
type ProcessInput struct {
	ProjectID   string
	Title       string // optional; defaults to the first line of the item
	Description string // optional; defaults to the rest of the item
	DeferUntil  string
	DeferReason string // optional, only with DeferUntil
	DueAt       string
	Flagged     bool
	Tags        []string // "key" or "key:value"
	// Someday files the item as a someday/maybe idea (HERO-147, HERO-315).
	Someday bool
}

// Service is the inbox use-case layer on top of thoughts and tasks.
type Service struct {
	thoughts thought.Service
	tasks    task.Service
	comments Commenter // optional: AddToTask (HERO-315)
	log      *zap.Logger
}

// New creates the service; all arguments are required.
func New(thoughts thought.Service, tasks task.Service, log *zap.Logger) (*Service, error) {
	if thoughts == nil || tasks == nil || log == nil {
		return nil, errors.New("inbox: thoughts, tasks and log are required")
	}
	return &Service{thoughts: thoughts, tasks: tasks, log: log}, nil
}

// Capture adds an item to the inbox.
func (s *Service) Capture(ctx context.Context, content string, source thoughtmodel.ThoughtSource) (*thoughtmodel.Thought, error) {
	if utf8.RuneCountInString(content) > 10000 {
		return nil, errx.Validation("inbox item must be 10000 characters or less")
	}
	return s.thoughts.Create(ctx, &thought.CreateInput{Content: content, Source: source})
}

// List returns unprocessed items, newest first.
//
// A notice the system wrote for the owner (thoughtmodel.TagNotice) is listed for
// a person only: an agent token never sees it.
func (s *Service) List(ctx context.Context) ([]*thoughtmodel.Thought, error) {
	items, err := s.thoughts.ListInbox(ctx)
	if err != nil || !isAgent(ctx) {
		return items, err
	}
	out := make([]*thoughtmodel.Thought, 0, len(items))
	for _, it := range items {
		if !it.IsNotice() {
			out = append(out, it)
		}
	}
	return out, nil
}

// Count is len(List) for a person, without loading the items (the sidebar
// badge). An agent never sees notices, so its count takes the list path.
func (s *Service) Count(ctx context.Context) (int, error) {
	if c, ok := s.thoughts.(interface {
		CountInbox(ctx context.Context) (int, error)
	}); ok && !isAgent(ctx) {
		return c.CountInbox(ctx)
	}
	items, err := s.List(ctx)
	return len(items), err
}

// isAgent reports whether the caller is an agent token, not a person.
func isAgent(ctx context.Context) bool {
	return actor.FromContext(ctx, tenant.Get(ctx)).Type == actor.TypeAgent
}

// refuseNoticeForAgent makes a notice invisible to an agent for every action on
// it: it answers as an item that does not exist.
func (s *Service) refuseNoticeForAgent(ctx context.Context, itemID string) error {
	if !isAgent(ctx) {
		return nil
	}
	item, err := s.thoughts.GetByID(ctx, itemID)
	if err != nil {
		return err
	}
	if item.IsNotice() {
		return errx.NotFound("inbox item not found")
	}
	return nil
}

// Process creates a task from the item and marks the item processed.
func (s *Service) Process(ctx context.Context, itemID string, in *ProcessInput) (*taskmodel.Task, error) {
	if err := s.refuseNoticeForAgent(ctx, itemID); err != nil {
		return nil, err
	}
	item, err := s.thoughts.GetByID(ctx, itemID)
	if err != nil {
		return nil, err
	}
	if item.Status == thoughtmodel.StatusCrystallized {
		return nil, errx.Conflict("inbox item is already processed")
	}
	if in.ProjectID == "" {
		return nil, errx.Validation("choose a project for the task")
	}
	title, desc := splitContent(item.Content)
	if strings.TrimSpace(in.Title) != "" {
		title = in.Title
	}
	if strings.TrimSpace(in.Description) != "" {
		desc = in.Description
	}
	t, err := s.tasks.Create(ctx, &task.CreateInput{
		ProjectID: in.ProjectID, Title: title, Description: desc,
		DeferUntil: in.DeferUntil, DeferReason: in.DeferReason, DueAt: in.DueAt, Flagged: in.Flagged,
	})
	if err != nil {
		return nil, err
	}
	// A refused tag (e.g. repo: of another project) must not fail the step:
	// the task already exists, and a retry would make a second one. The
	// refusal is written into the task's description instead (HERO-179).
	var refused []string
	for _, raw := range in.Tags {
		key, value, _ := strings.Cut(raw, ":")
		if _, err := s.tasks.SetTag(ctx, t.ID.Hex(), key, value); err != nil {
			logctx.L(ctx, s.log).Warn("tag processed task", zap.String("tag", raw), zap.Error(err))
			refused = append(refused, raw+" ("+err.Error()+")")
		}
	}
	if len(refused) > 0 {
		if _, err := task.UpdateCompared(ctx, s.tasks, t.ID.Hex(), func(t *taskmodel.Task) (*task.UpdateInput, error) {
			note := strings.TrimSpace(t.Description + "\n\nTags not set: " + strings.Join(refused, "; "))
			return &task.UpdateInput{Description: &note}, nil
		}); err != nil {
			logctx.L(ctx, s.log).Error("note refused tags", zap.String("task", t.Key), zap.Error(err))
		}
	}
	if in.Someday {
		st := taskmodel.StatusSomeday
		if _, err := s.tasks.Update(ctx, t.ID.Hex(), &task.UpdateInput{Status: &st}); err != nil {
			return nil, err
		}
	}
	if _, err := s.thoughts.CrystallizeToTask(ctx, item.ID.Hex(), t.Key); err != nil {
		// The task exists; leaving the item in the inbox is the safe failure.
		logctx.L(ctx, s.log).Error("mark inbox item processed", zap.String("item", itemID), zap.Error(err))
	}
	return s.tasks.GetByID(ctx, t.ID.Hex())
}

// Discard removes an item that needs no action (GTD "trash").
func (s *Service) Discard(ctx context.Context, itemID string) error {
	if err := s.refuseNoticeForAgent(ctx, itemID); err != nil {
		return err
	}
	return s.thoughts.Delete(ctx, itemID)
}

// Edit replaces the text of an inbox item before it is processed (HERO-133).
func (s *Service) Edit(ctx context.Context, itemID, content string) (*thoughtmodel.Thought, error) {
	if err := s.refuseNoticeForAgent(ctx, itemID); err != nil {
		return nil, err
	}
	return s.thoughts.UpdateContent(ctx, itemID, content)
}

// splitContent uses the first line as title (truncated to the task limit)
// and keeps the remaining text, or the full text when truncated, as description.
func splitContent(content string) (title, desc string) {
	content = strings.TrimSpace(content)
	first, rest, _ := strings.Cut(content, "\n")
	title = strings.TrimSpace(first)
	desc = strings.TrimSpace(rest)
	if r := []rune(title); len(r) > maxTitleLen {
		title = string(r[:maxTitleLen-1]) + "…"
		desc = content
	}
	return title, desc
}
