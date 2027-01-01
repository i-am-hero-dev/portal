// Package service — close_direct.go lets the owner close a task straight to
// done from any status in the web UI (HERO-249), keeping the transition
// trail that webhooks, delivery and reports listen to.
package service

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

const (
	// minCloseExplanation is the shortest explanation of a direct close.
	minCloseExplanation = 10
	// closeExplanationMsg is spelled out so the form says what to fix.
	closeExplanationMsg = "explain why the task is closed without review: at least 10 characters, a real sentence (not just \"done\" or \"ok\")"
)

// validCloseExplanation trims s and checks it: long enough (runes, not
// bytes), within the history-line limit, and not one word repeated ("done
// done done", "ok. ok. ok."), which would pass a plain length check.
func validCloseExplanation(s string) (string, error) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if n < minCloseExplanation || n > maxCancelReason {
		return "", errx.Validation(closeExplanationMsg)
	}
	words := map[string]bool{}
	for _, w := range strings.Fields(strings.ToLower(s)) {
		w = strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		if w != "" {
			words[w] = true
		}
	}
	if len(words) < 2 {
		return "", errx.Validation(closeExplanationMsg)
	}
	return s, nil
}

// closeDirect closes the task to done through the ordinary Update path, one
// workflow step at a time, so every step is a real transition: history entry
// (marked Auto, reason = the explanation), audit row, task.updated event,
// watchers, and task.completed at the end. Nothing is written by hand here.
//
// All refusals that can be known up front (not the owner, bad explanation,
// open dependencies, open subtasks) are checked before the first step, so a
// refused close leaves the task untouched instead of half-moved.
func (s *TaskService) closeDirect(ctx context.Context, id string, input *task.UpdateInput) (*model.Task, error) {
	tenantID := tenant.MustGet(ctx)
	// Defence in depth: the REST and MCP handlers never set CloseDirect, but
	// an agent actor must not get a shortcut even if some code path did.
	if actor.FromContext(ctx, tenantID).Type != actor.TypeUser {
		return nil, errx.Forbidden("only the owner can close a task directly; agents move it to review")
	}
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	if t.Status == model.StatusDone {
		return nil, errx.Conflict("task is already done")
	}
	// Also at the last step; here before the first, so that a refusal moves nothing. Before the
	// other checks: a gap's open question must not hide which finding blocks.
	if _, err = s.checkEpicGate(ctx, t, shownTo(ctx, input)); err != nil {
		return nil, err
	}
	if err = s.checkDependenciesDone(ctx, t); err != nil {
		return nil, err
	}
	if err = s.checkQuestionsAnswered(t); err != nil {
		return nil, err
	}
	// After the questions: someone who cannot close the task yet is told so
	// before being asked to type an explanation.
	if input.Reason == nil {
		return nil, errx.Validation(closeExplanationMsg)
	}
	why, err := validCloseExplanation(*input.Reason)
	if err != nil {
		return nil, err
	}
	if err = s.checkSubtasksClosed(ctx, t, input); err != nil {
		return nil, err
	}
	steps, err := s.pathToDone(ctx, t)
	if err != nil {
		return nil, err
	}
	var last *model.Task
	for _, st := range steps {
		step := st
		last, err = s.Update(ctx, id, &task.UpdateInput{
			Status: &step, Reason: &why, Auto: true,
			// A direct close is not a hand-over: unreported scenarios and open
			// subtasks were already decided above.
			HandOverUnreported: true, CloseWithOpenSubtasks: true,
			QAConfirm: input.QAConfirm,
			// The final step must reach done even in a workflow without the edge.
			Checkoff: step == model.StatusDone,
		})
		if err != nil {
			return nil, err
		}
	}
	return last, nil
}

// pathToDone lists the statuses to pass, ending with done: the project's
// workflow path (todo → in_progress → review → done in the default one). A
// cancelled or parked task is first reactivated to in_progress, which
// Update allows from those statuses. When the workflow has no path, done is
// reached in one step.
func (s *TaskService) pathToDone(ctx context.Context, t *model.Task) ([]string, error) {
	proj, err := s.projectStorage.FindByID(ctx, t.ProjectID)
	if err != nil {
		return nil, err
	}
	wf := proj.Settings.StatusWorkflow
	if wf == nil {
		wf = model.DefaultWorkflow()
	}
	from := t.WorkStatus()
	var steps []string
	if from == model.StatusCancelled || from == model.StatusSomeday {
		if !wf.HasStatus(model.StatusInProgress) {
			return []string{model.StatusDone}, nil
		}
		steps, from = append(steps, model.StatusInProgress), model.StatusInProgress
	}
	if from == model.StatusDone {
		return steps, nil
	}
	path := wf.PathTo(from, model.StatusDone)
	if len(path) == 0 {
		path = []string{model.StatusDone}
	}
	return append(steps, path...), nil
}
