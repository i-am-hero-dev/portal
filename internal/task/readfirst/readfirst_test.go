package readfirst

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

type stub struct {
	parent     *model.Task
	parentErr  error
	subtasks   []*model.Task
	comments   []*model.Comment
	commentErr error
}

func (s stub) GetByID(context.Context, string) (*model.Task, error) { return s.parent, s.parentErr }
func (s stub) ListSubtasks(context.Context, string) ([]*model.Task, error) {
	return s.subtasks, nil
}

func (s stub) ListByTask(context.Context, string) ([]*model.Comment, error) {
	return s.comments, s.commentErr
}

func review(verdict string) *model.Comment {
	return &model.Comment{Review: &model.Review{Verdict: verdict}}
}

func child(key, title, status string) *model.Task {
	return &model.Task{ID: bson.NewObjectID(), Key: key, Title: title, Status: status}
}

func TestFor(t *testing.T) {
	epic := child("DEMO-1", "epic", "todo")
	own := child("DEMO-2", "own", "in_progress")
	own.ParentTaskID = &epic.ID
	alone := child("DEMO-9", "alone", "todo")
	siblings := func() []*model.Task {
		return []*model.Task{child("DEMO-3", "waits", "todo"), own, child("DEMO-4", "over", "done"), child("DEMO-5", "say \"hi\"\nand go", "in_progress")}
	}

	got, err := Builder{Tasks: stub{}, Comments: stub{}}.For(t.Context(), alone)
	require.NoError(t, err)
	assert.Equal(t, `Read first: get_task {"task_key":"DEMO-9","view":"brief"}.`+stateChange, got, "no epic, no back")

	s := stub{parent: epic, subtasks: siblings(), comments: []*model.Comment{review(model.ReviewBack)}}
	got, err = Builder{Tasks: s, Comments: s, ToAuthor: true}.For(t.Context(), own)
	require.NoError(t, err)
	assert.Equal(t, `Read first: get_task {"task_key":"DEMO-2","view":"brief"}.`+stateChange+`
Scope: the open points of its newest review. Name those you fix in your first progress comment; anything new is a follow-up task.
Epic: DEMO-1. Its other open tasks own their work: do not change it, open one only if you touch its area, and name such ones in your first progress comment.
DEMO-5 — "say \"hi\" and go" — in_progress
DEMO-3 — "waits" — todo`, got)

	got, err = Builder{Tasks: s, Comments: s, Conflict: true}.For(t.Context(), alone)
	require.NoError(t, err)
	assert.NotContains(t, got, "Scope:", "no review sets the scope of a conflict")

	s = stub{comments: []*model.Comment{review(model.ReviewBack)}}
	got, err = Builder{Tasks: s, Comments: s, ToAuthor: true}.For(t.Context(), alone)
	require.NoError(t, err)
	assert.Equal(t, `Read first: get_task {"task_key":"DEMO-9","view":"brief"}.`+stateChange+`
Scope: the open points of its newest review. Name those you fix in your first progress comment; anything new is a follow-up task.`, got, "a back without an epic")

	s = stub{parent: epic, subtasks: []*model.Task{own}, comments: []*model.Comment{review(model.ReviewBack), review(model.ReviewOK)}}
	got, err = Builder{Tasks: s, Comments: s, ToAuthor: true}.For(t.Context(), own)
	require.NoError(t, err)
	assert.NotContains(t, got, "Scope", "the newest review is an ok")
	assert.True(t, strings.HasSuffix(got, "Epic: DEMO-1."), got)
}

// An agent that did not write the reviewed commit is told what was said before it.
func TestFor_AnotherAuthor(t *testing.T) {
	at := time.Date(2026, 12, 28, 10, 5, 0, 0, time.UTC)
	handedOver := func(at time.Time, state, sha string) *model.Comment {
		return &model.Comment{CreatedAt: at, Report: &model.Report{State: state, Commits: []model.CommitRef{{SHA: sha}}}}
	}
	report := handedOver(at, model.ReportReadyForReview, "bbbbbbbbb")
	first, second := review(model.ReviewBack), review(model.ReviewBack)
	first.Review.SHA, second.Review.SHA = strings.Repeat("a", 40), strings.Repeat("b", 40)
	s := stub{comments: []*model.Comment{first, report, second}}
	got, err := Builder{Tasks: s, Comments: s}.For(t.Context(), child("DEMO-9", "alone", "in_progress"))
	require.NoError(t, err)
	assert.Contains(t, got, `Before the code read its hand-over of 28 Dec 10:05 UTC and the earlier verdicts (newest first: back on bbbbbbbb, back on aaaaaaaa): get_task {"task_key":"DEMO-9","comments":true}.`)

	// Rounds that overlap: a hand-over of another commit, a report of progress, and
	// verdicts that count for nothing come after the hand-over that was reviewed.
	late, unknown := review(model.ReviewBack), review(model.ReviewOK)
	late.Review.SHA, late.Review.Late = strings.Repeat("c", 40), true
	unknown.Review.SHA, unknown.Review.ReviewerUnknown = strings.Repeat("d", 40), true
	s = stub{comments: []*model.Comment{
		handedOver(at.Add(-time.Hour), model.ReportReadyForReview, "aaaaaaaaa"), first, report,
		handedOver(at.Add(time.Minute), model.ReportReadyForReview, "eeeeeeeee"), handedOver(at.Add(2*time.Minute), model.ReportWorking, "bbbbbbbbb"),
		second, unknown, late,
	}}
	got, err = Builder{Tasks: s, Comments: s}.For(t.Context(), child("DEMO-9", "alone", "in_progress"))
	require.NoError(t, err)
	assert.Contains(t, got, `read its hand-over of 28 Dec 10:05 UTC and the earlier verdicts (newest first: back on bbbbbbbb, back on aaaaaaaa): get_task`)

	s = stub{comments: []*model.Comment{handedOver(at, model.ReportReadyForReview, "aaaaaaaaa"), second}}
	got, err = Builder{Tasks: s, Comments: s}.For(t.Context(), child("DEMO-9", "alone", "in_progress"))
	require.NoError(t, err)
	assert.Contains(t, got, "Before the code read the earlier verdicts (newest first: back on bbbbbbbb)", "no hand-over names the commit")

	// A back that names no commit is about the newest hand-over, not about what a later
	// report of progress names.
	s = stub{comments: []*model.Comment{
		handedOver(at.Add(-time.Hour), model.ReportReadyForReview, "aaaaaaaaa"), report,
		handedOver(at.Add(time.Minute), model.ReportWorking, "aaaaaaaaa"), review(model.ReviewBack),
	}}
	got, err = Builder{Tasks: s, Comments: s}.For(t.Context(), child("DEMO-9", "alone", "in_progress"))
	require.NoError(t, err)
	assert.Contains(t, got, "read its hand-over of 28 Dec 10:05 UTC and")
}

func TestFor_Errors(t *testing.T) {
	own := child("DEMO-2", "own", "todo")
	id := bson.NewObjectID()
	own.ParentTaskID = &id

	got, err := Builder{Tasks: stub{parentErr: task.ErrTaskNotFound}, Comments: stub{}}.For(t.Context(), own)
	require.NoError(t, err)
	assert.NotContains(t, got, "Epic")

	_, err = Builder{Tasks: stub{parentErr: errors.New("db down")}, Comments: stub{}}.For(t.Context(), own)
	require.Error(t, err)
	_, err = Builder{Tasks: stub{}, Comments: stub{commentErr: errors.New("db down")}}.For(t.Context(), own)
	require.Error(t, err)
}

func TestText_StaysShort(t *testing.T) {
	many := make([]*model.Task, 0, 300)
	for i := range 300 {
		many = append(many, child(fmt.Sprintf("PROJECT-%d", 10000+i), strings.Repeat("\"довга назва\" ", 30), "in_progress"))
	}
	said := make([]*model.Comment, 0, 40)
	for range 20 {
		said = append(said, &model.Comment{Report: &model.Report{State: model.ReportReadyForReview, Commits: []model.CommitRef{{SHA: strings.Repeat("a", 40)}}}}, &model.Comment{Review: &model.Review{Verdict: model.ReviewBack, SHA: strings.Repeat("a", 40)}})
	}
	longest := strings.Repeat("s", 150) + history("PROJECT-10999", said, said[len(said)-1])
	for n := range len(many) {
		got := text("PROJECT-10999", "PROJECT-10998", longest, many[:n])
		require.LessOrEqual(t, utf8.RuneCountInString(got), MaxChars, n)
		if n > maxSiblings {
			require.Regexp(t, `\nand \d+ more$`, got)
		}
	}
	few := make([]*model.Task, 0, 12)
	for i := range 12 {
		few = append(few, child(fmt.Sprintf("D-%d", i), "x", "todo"))
	}
	got := text("D-90", "D-91", "", few)
	assert.Contains(t, got, "D-9 —")
	assert.True(t, strings.HasSuffix(got, "\nand 2 more"), got)
}

// Every executor gets the pointer, also after a back.
func TestText_PointsAtTheStateChangeSkill(t *testing.T) {
	for _, scope := range []string{"", "\nScope: x"} {
		assert.Contains(t, text("DEMO-2", "", scope, nil), "\nBefore the first edit, if the repo has .claude/skills/state-change/SKILL.md and you change state that several actors write")
	}
}
