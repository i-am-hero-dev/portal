package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// PositionIn names one side of a decision that two models discussed.
type PositionIn struct {
	CommentID string `json:"comment_id" jsonschema:"id of the comment on this task that holds the position and its reasons (comment_task and review_task return it, get_task with comments lists it)"`
	Model     string `json:"model" jsonschema:"the model that wrote it, such as Claude Opus or GPT Codex; max 60 characters"`
}

// howToSettle tells an agent whose question was refused what to do instead.
const howToSettle = ". Nothing was stored. The owner is asked only when two models cannot agree. Write your options and your recommendation as a comment on the task (comment_task, type decision) and have a session of another model answer there: a comment that starts with \"Agree\", or a better option and why. " +
	"If it agrees, that is the decision: record it with answer and both comments in positions, and go on. If it does not, ask with both comments in positions. " +
	"Only for what the owner alone can give (a secret, an account, money, lost data, something public, access) say what it is in owner_hands with its kind instead, never a shell command: after the yes a session does the step. Text that iamhero or an agent can read, such as the log of a failed check (release_status), is no such thing: read it. answer without positions is only what the owner said in the chat"

// alreadyAgreed answers an open question whose two positions agree.
const alreadyAgreed = ": the later of the two comments agrees, so there is nothing to ask. Nothing was stored. Record it: the same call with answer, what the two agreed on, and without commits. " +
	"If it needs the owner's permission (money, lost data, something public, access), ask with owner_hands and its kind, without positions. " +
	"If a point is still open, say it in a new decision comment that does not start with \"Agree\" and give that one"

// checkSettled refuses questions that two models did not discuss first. An open
// one needs both positions, or what only the owner can give (checkHands). One with an
// answer is the owner's own word from the chat, or, with positions, what the
// models agreed on.
func checkSettled(qs []QuestionIn) error {
	for i := range qs {
		q := &qs[i]
		label := fmt.Sprintf("question %d", i+1)
		hands := taskmodel.CleanQuestionText(q.OwnerHands) != ""
		answered := taskmodel.CleanQuestionText(q.Answer) != ""
		if err := checkHands(q, label); err != nil {
			return err
		}
		switch {
		case len(q.Positions) == 0 && !hands && !answered:
			return errx.Validation(label + " has no positions" + howToSettle)
		case len(q.Positions) != 0 && len(q.Positions) != 2:
			return errx.Validation(label + ": positions are two comments, yours and the other model's" + howToSettle)
		}
	}
	return nil
}

// sides are the two positions on a question, when the later one was written, and who
// answered when the recommendation became the answer. Empty for a question without positions.
type sides struct {
	said       []taskmodel.Position
	at         time.Time
	recordedBy string
}

// positions reads both sides of a question from the comments of its task. They
// must be of two agent sessions and name two models. With an answer the later one
// must agree with the other; without one it must not, there is nothing to ask then. When
// two models agree on what they settle (AgreedKinds), the recommendation becomes the answer.
func (s *Server) positions(ctx context.Context, t *taskmodel.Task, qs []QuestionIn) ([]sides, error) {
	out := make([]sides, len(qs))
	if !slices.ContainsFunc(qs, func(q QuestionIn) bool { return len(q.Positions) > 0 }) {
		return out, nil
	}
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return nil, err
	}
	same, err := s.sameSession(ctx)
	if err != nil {
		return nil, err
	}
	for i := range qs {
		if len(qs[i].Positions) == 0 {
			continue
		}
		label := fmt.Sprintf("question %d", i+1)
		var said []*taskmodel.Comment
		for _, p := range qs[i].Positions {
			at := slices.IndexFunc(comments, func(c *taskmodel.Comment) bool { return c.ID.Hex() == strings.TrimSpace(p.CommentID) })
			if at < 0 {
				return nil, errx.Validation(fmt.Sprintf("%s: %s has no comment %q. Nothing was stored", label, t.Key, p.CommentID))
			}
			c := comments[at]
			if c.AuthorType != string(actor.TypeAgent) {
				return nil, errx.Validation(label + ": a position is a comment of an agent. Nothing was stored")
			}
			if c.MergedFrom != "" {
				return nil, errx.Validation(label + ": a position is a comment that was written on this task, and this one came with a task that was merged into it. Nothing was stored")
			}
			if c.Type != taskmodel.CommentDecision && c.Type != taskmodel.CommentReview {
				return nil, errx.Validation(label + ": a position is a comment of type decision, or a review" + howToSettle)
			}
			said = append(said, c)
			out[i].said = append(out[i].said, taskmodel.NewPosition(c, p.Model))
		}
		a, b, last := out[i].said[0], out[i].said[1], later(said[0], said[1])
		out[i].at = last.CreatedAt
		agreed, answered := last.Agrees(), taskmodel.CleanQuestionText(qs[i].Answer) != ""
		switch {
		case a.Model == "" || b.Model == "":
			return nil, errx.Validation(label + ": name the model of each position. Nothing was stored")
		case sameModel(a.Model, b.Model):
			return nil, errx.Validation(label + ": " + a.Model + " and " + b.Model + " are one model, a second opinion is of another model" + howToSettle)
		case same(said[0].AuthorID, said[1].AuthorID):
			return nil, errx.Validation(label + ": both comments are of one session, the other model writes its own" + howToSettle)
		case (answered || agreed) && t.Prompts().OneModel(said, comments):
			return nil, errx.Validation(label + ": this is about a question of iamhero that a hold waits on, and only one model spoke. When that question is one of the two comments, the other one has to be of the model that the hold on it waits for. When a person put that hold, you hold it yourself, or a comment only names the question, it takes comments of both models, written after the question: one that names the id of the question of iamhero, and the answer to that. Nothing was stored")
		case unclearOrder(said[0], said[1]):
			return nil, errx.Validation(label + ": both comments have the same time, so nobody can tell which one answers the other. Nothing was stored. Write the answer again as a new decision comment and give that one")
		case answered && !agreed:
			return nil, errx.Validation(label + ": the later of the two comments does not agree, so nothing is settled" + howToSettle)
		case agreed && !answered && taskmodel.CleanQuestionText(qs[i].OwnerHands) != "":
			// checkHands let only AgreedKinds have positions
			qs[i].Answer, out[i].recordedBy = qs[i].Recommended, taskmodel.ByOrchestrator
		case agreed && !answered:
			return nil, errx.Validation(label + alreadyAgreed)
		}
	}
	return out, nil
}
