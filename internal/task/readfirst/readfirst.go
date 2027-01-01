// Package readfirst builds the short text that goes with a task handed to an
// agent: what to read, and which open tasks beside it belong to somebody else.
// It points at the data and never repeats it.
package readfirst

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

const (
	// MaxChars bounds the whole text.
	MaxChars = 1000 // the runner cuts there too
	// maxSiblings and maxTitle bound the list of the tasks beside this one.
	maxSiblings = 10
	maxTitle    = 40
	// maxVerdicts bounds the verdicts that are named.
	maxVerdicts = 5
	// moreRoom is kept for the line that counts the siblings left out.
	moreRoom = 24
)

// stateChange points at a file and not at a skill by its name: Codex and an agent
// without the project's settings know no skills. The hub cannot tell whether the repo has
// the file, nor what the change will touch, so the agent decides.
const stateChange = "\nBefore the first edit, if the repo has .claude/skills/state-change/SKILL.md and you change state that several actors write (heads, holds, claims, merges, counters): read it and do what it says."

// WithoutTools is the text for an agent that has no iamhero tools, such as a hosted
// Codex session: it cannot read the task or comment on it, its prompt has the task.
const WithoutTools = "Read first:" + stateChange + " You have no iamhero tools: put the table in your answer, before the change."

// Tasks reads the epic and the tasks in it.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*model.Task, error)
	ListSubtasks(ctx context.Context, parentID string) ([]*model.Task, error)
}

// Comments reads the reviews of a task, the oldest first.
type Comments interface {
	ListByTask(ctx context.Context, taskID string) ([]*model.Comment, error)
}

// Builder builds the text.
type Builder struct {
	Tasks    Tasks
	Comments Comments
	// ToAuthor: the agent wrote the commit that a review sent back, so it knows the
	// history of the task.
	ToAuthor bool
	// Conflict: the back is of a merge conflict, so no review sets its scope.
	Conflict bool
}

// For is the text for the agent that gets t.
func (b Builder) For(ctx context.Context, t *model.Task) (string, error) {
	comments, err := b.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return "", fmt.Errorf("read the reviews of %s: %w", t.Key, err)
	}
	last, _, _ := model.LastVerdict(model.OwnComments(comments))
	epic, siblings, err := b.epic(ctx, t)
	if err != nil {
		return "", err
	}
	scope := ""
	if !b.Conflict && last != nil && last.Review.Verdict == model.ReviewBack {
		scope = "\nScope: the open points of its newest review. Name those you fix in your first progress comment; anything new is a follow-up task."
		if !b.ToAuthor {
			scope += history(t.Key, comments, last)
		}
	}
	return text(t.Key, epic, scope, siblings), nil
}

// epic is the key of the parent of t and the open tasks beside t. A parent that
// is gone, or that the caller may not see, is no parent.
func (b Builder) epic(ctx context.Context, t *model.Task) (key string, siblings []*model.Task, err error) {
	if t.ParentTaskID == nil {
		return "", nil, nil
	}
	parent, err := b.Tasks.GetByID(ctx, t.ParentTaskID.Hex())
	if errors.Is(err, task.ErrTaskNotFound) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("read the epic of %s: %w", t.Key, err)
	}
	all, err := b.Tasks.ListSubtasks(ctx, parent.ID.Hex())
	if err != nil {
		return "", nil, fmt.Errorf("read the tasks of %s: %w", parent.Key, err)
	}
	siblings = slices.DeleteFunc(all, func(s *model.Task) bool { return s.ID == t.ID || model.IsClosed(s.Status) })
	slices.SortStableFunc(siblings, func(a, b *model.Task) int { return rank(a) - rank(b) })
	return parent.Key, siblings, nil
}

// rank puts first the tasks that somebody may be changing now.
func rank(t *model.Task) int {
	switch t.Status {
	case model.StatusInProgress:
		return 0
	case model.StatusReview:
		return 1
	}
	return 2
}

// history names what another agent did on the task before: the hand-over of the
// commit that the newest verdict sent back, and the newest verdicts that count.
func history(key string, comments []*model.Comment, last *model.Comment) string {
	handedOver := ""
	if c := model.HandOverOf(comments, last); c != nil {
		handedOver = "its hand-over of " + c.CreatedAt.UTC().Format("2 Jan 15:04") + " UTC and "
	}
	var verdicts []string
	for _, c := range slices.Backward(model.CountingVerdicts(comments)) {
		if len(verdicts) == maxVerdicts {
			break
		}
		v := c.Review.Verdict
		if sha := c.Review.SHA; sha != "" {
			v += " on " + sha[:min(8, len(sha))]
		}
		verdicts = append(verdicts, v)
	}
	return fmt.Sprintf("\nAnother agent may have written the reviewed commit. Before the code read %sthe earlier verdicts (newest first: %s): get_task {\"task_key\":%q,\"comments\":true}.",
		handedOver, strings.Join(verdicts, ", "), key)
}

func text(key, epic, scope string, siblings []*model.Task) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Read first: get_task {\"task_key\":%q,\"view\":\"brief\"}.", key)
	out.WriteString(stateChange)
	out.WriteString(scope)
	if epic == "" {
		return out.String()
	}
	fmt.Fprintf(&out, "\nEpic: %s.", epic)
	if len(siblings) == 0 {
		return out.String()
	}
	out.WriteString(" Its other open tasks own their work: do not change it, open one only if you touch its area, and name such ones in your first progress comment.")
	left := MaxChars - utf8.RuneCountInString(out.String()) - moreRoom
	shown := 0
	for _, s := range siblings {
		line := fmt.Sprintf("\n%s — %q — %s", s.Key, short(s.Title), s.Status)
		left -= utf8.RuneCountInString(line)
		if shown == maxSiblings || left < 0 {
			break
		}
		out.WriteString(line)
		shown++
	}
	if more := len(siblings) - shown; more > 0 {
		fmt.Fprintf(&out, "\nand %d more", more)
	}
	return out.String()
}

// short is a title on one line, cut. Quoted, it reads as a name and not as an order.
func short(title string) string {
	r := []rune(strings.Join(strings.Fields(title), " "))
	if len(r) > maxTitle {
		r = append(r[:maxTitle-1], '…')
	}
	return string(r)
}
