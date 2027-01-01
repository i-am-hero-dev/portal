package mcpserver

import (
	"context"
	"slices"
	"strings"
	"time"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// checkHands says what is wrong with owner_hands and kind of a new question, nil when nothing
// is or when it has neither.
func checkHands(q *QuestionIn, label string) error {
	hands, kind := taskmodel.CleanQuestionText(q.OwnerHands) != "", strings.TrimSpace(q.Kind)
	approves := len(q.Commits) > 0 || q.Publish != nil
	agreed := slices.Contains(taskmodel.AgreedKinds, kind)
	switch {
	case kind != "" && !agreed && !slices.Contains(taskmodel.OwnerKinds, kind):
		return errx.Validation(label + ": there is no kind " + kind + ": " + taskmodel.KindChoice + ". Nothing was stored")
	case kind != "" && !hands:
		return errx.Validation(label + ": kind goes with owner_hands, which names the thing. Nothing was stored")
	case !hands:
		return nil
	case kind == "" && !approves:
		return errx.Validation(label + ": owner_hands needs a kind: " + taskmodel.KindChoice + ". Nothing was stored")
	case approves && agreed:
		return errx.Validation(label + ": only the owner approves commits and publishes: leave kind out. Nothing was stored")
	case agreed && len(q.Positions) != 2:
		return errx.Validation(label + ": two models settle the kind " + kind + ", the owner is asked only when they do not agree. Give both comments in positions" + howToSettle)
	case !agreed && (taskmodel.CleanQuestionText(q.Answer) != "" || len(q.Positions) > 0):
		return errx.Validation(label + ": owner_hands of a kind that only the owner gives goes alone, without answer and positions. Nothing was stored")
	}
	return nil
}

// answersOpen reports whether the call answers open questions by their ids. A call does
// that or asks new ones, not both.
func answersOpen(qs []QuestionIn) (bool, error) {
	n := 0
	for i := range qs {
		q := &qs[i]
		if q.ID = strings.TrimSpace(q.ID); q.ID == "" {
			continue
		}
		n++
		if q.Text+q.Why+q.Recommended+q.Tried+q.OwnerHands+q.Replaces != "" || q.Publish != nil || len(q.Commits) > 0 {
			return false, errx.Validation(q.ID + ": with id give only answer, positions and kind, the question itself stays as it was asked. Nothing was stored")
		}
	}
	if n > 0 && n < len(qs) {
		return false, errx.Validation("one call answers open questions by id, or asks new ones: make two calls. Nothing was stored")
	}
	return n > 0, nil
}

// answerOpen answers open questions by their ids: with what two models agreed on, or with
// what the owner said in the chat.
func (s *Server) answerOpen(ctx context.Context, desk task.QuestionDesk, t *taskmodel.Task, qs []QuestionIn) (AskOwnerOut, error) {
	asked := make([]time.Time, len(qs))
	tok := tokenhandlers.TokenFromContext(ctx)
	run := tok != nil && tok.IsRun()
	for i := range qs {
		in := &qs[i]
		q := t.Question(in.ID)
		if q == nil {
			return AskOwnerOut{}, errx.NotFound("no question " + in.ID + " on " + t.Key)
		}
		if q.AnsweredAt != nil {
			return AskOwnerOut{}, errx.Conflict("question " + q.ID + " is already answered: read it with get_task")
		}
		if _, err := q.MaySettle(strings.TrimSpace(in.Kind)); err != nil {
			return AskOwnerOut{}, err
		}
		switch n := len(in.Positions); {
		case run && !tok.IsOrchestrator() && q.Kind == "" && q.OwnerHands != "":
			return AskOwnerOut{}, errx.Forbidden(q.ID + " does not say what kind of thing it asks for, and a run may not decide that: leave it to a session or the orchestrator")
		case taskmodel.CleanQuestionText(in.Answer) == "":
			return AskOwnerOut{}, errx.Validation(q.ID + ": give answer: what the two agreed on, with their comments in positions, or what the owner said in the chat. Nothing was stored")
		case n == 0 && run:
			return AskOwnerOut{}, errx.Forbidden(q.ID + ": nobody talks to a run in a chat, so it has no answer of the owner to write down. What two models agreed on is recorded with their positions")
		case n != 0 && n != 2:
			return AskOwnerOut{}, errx.Validation(q.ID + ": positions are two comments, yours and the other model's" + howToSettle)
		}
		asked[i] = q.AskedAt
	}
	sides, err := s.positions(ctx, t, qs)
	if err != nil {
		return AskOwnerOut{}, err
	}
	out := AskOwnerOut{Note: "answered: the owner is not asked any more, and the task no longer waits for it"}
	answers := make([]task.QuestionSettled, len(qs))
	for i := range qs {
		if len(sides[i].said) > 0 && !sides[i].at.After(asked[i]) {
			return AskOwnerOut{}, staleAgreement(qs[i].ID)
		}
		answers[i] = task.QuestionSettled{QuestionID: qs[i].ID, Answer: qs[i].Answer, Kind: strings.TrimSpace(qs[i].Kind), Positions: sides[i].said}
		out.IDs = append(out.IDs, qs[i].ID)
	}
	if _, err = desk.SettleQuestions(ctx, t.ID.Hex(), answers); err != nil {
		return AskOwnerOut{}, err
	}
	return out, nil
}

// refuseRunReplaces: nobody talks to a run in a chat, so it cannot write down that the
// owner decided something anew.
func refuseRunReplaces(ctx context.Context, qs []QuestionIn, both []sides) error {
	if tok := tokenhandlers.TokenFromContext(ctx); tok == nil || !tok.IsRun() {
		return nil
	}
	for i := range qs {
		if q := &qs[i]; strings.TrimSpace(q.Replaces) != "" && taskmodel.CleanQuestionText(q.Answer) != "" && len(both[i].said) == 0 {
			return errx.Forbidden("a run has no answer of the owner to put in place of " + q.Replaces + ": ask, with replaces and without answer. Nothing was stored")
		}
	}
	return nil
}
