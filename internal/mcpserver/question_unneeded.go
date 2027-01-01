package mcpserver

import (
	"context"
	"strings"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// endsUnneeded reports whether the call closes questions as no longer needed. A call does
// only that, or none of it.
func endsUnneeded(qs []QuestionIn) (bool, error) {
	n := 0
	for i := range qs {
		q := &qs[i]
		if !q.Unneeded {
			continue
		}
		n++
		if strings.TrimSpace(q.ID) == "" || strings.TrimSpace(q.MergePR) != "" {
			return false, errx.Validation("no_longer_needed closes a question that is open: give its id, answer (what happened) and positions, nothing of a new question. Nothing was stored")
		}
	}
	if n > 0 && n < len(qs) {
		return false, errx.Validation("one call closes questions with no_longer_needed, or does something else: make two calls. Nothing was stored")
	}
	return n > 0, nil
}

// closeUnneeded closes open access questions whose thing has happened or that nobody needs
// any more. Two models say so in their comments; iamhero does not check what they say.
func (s *Server) closeUnneeded(ctx context.Context, desk task.QuestionDesk, t *taskmodel.Task, qs []QuestionIn) (AskOwnerOut, error) {
	if tok := tokenhandlers.TokenFromContext(ctx); tok != nil && tok.IsRun() && !tok.IsOrchestrator() {
		return AskOwnerOut{}, errx.Forbidden("a run closes no question of the owner: leave it to a session or the orchestrator. Nothing was stored")
	}
	if t.Status == taskmodel.StatusCancelled {
		return AskOwnerOut{}, errx.Conflict(t.Key + " is cancelled: that says what becomes of its questions. Nothing was stored")
	}
	for i := range qs {
		in := &qs[i]
		q := t.Question(in.ID)
		if q == nil {
			return AskOwnerOut{}, errx.NotFound("no question " + in.ID + " on " + t.Key)
		}
		if err := q.MayEnd(strings.TrimSpace(in.Kind)); err != nil {
			return AskOwnerOut{}, err
		}
		switch {
		case taskmodel.CleanQuestionText(in.Answer) == "":
			return AskOwnerOut{}, errx.Validation(q.ID + ": say in answer what happened and name it: the pull request, the commit, the run, the comment or the change. Nothing was stored")
		case len(in.Positions) != 2:
			return AskOwnerOut{}, errx.Validation(q.ID + ": give both comments in positions: yours, and the one of another model that starts with \"Agree\" and is newer than the question. Nothing was stored")
		}
	}
	both, err := s.positions(ctx, t, qs)
	if err != nil {
		return AskOwnerOut{}, err
	}
	out := AskOwnerOut{Note: "closed as no longer needed: the task no longer waits for it. This is no yes of the owner: what the question asked for stays forbidden"}
	ends := make([]task.QuestionSettled, len(qs))
	for i := range qs {
		if !both[i].at.After(t.Question(qs[i].ID).AskedAt) {
			return AskOwnerOut{}, staleAgreement(qs[i].ID)
		}
		ends[i] = task.QuestionSettled{QuestionID: qs[i].ID, Answer: qs[i].Answer, Kind: strings.TrimSpace(qs[i].Kind), Positions: both[i].said}
		out.IDs = append(out.IDs, qs[i].ID)
	}
	if _, err = desk.CloseUnneeded(ctx, t.ID.Hex(), ends); err != nil {
		return AskOwnerOut{}, err
	}
	return out, nil
}

// staleAgreement refuses a comment that agrees and is not newer than the question.
func staleAgreement(id string) error {
	return errx.Validation(id + ": the comment that agrees is older than the question, so it is about something else or was taken back. Only an agreement written after the question answers it. Nothing was stored")
}
