package model

import (
	"fmt"
	"time"

	"iamhero.dev/pkg/errx"
)

// AskedAgainAs is the id of the question that asks qid again, "" when there is none. One
// that is answered or closed by now still counts: a question is asked again only once.
func (t *Task) AskedAgainAs(qid string) string {
	for i := range t.Questions {
		if t.Questions[i].AsksAgain == qid {
			return t.Questions[i].ID
		}
	}
	return ""
}

// AskAgain is the new question for one that two models closed as no longer needed, asked
// by the owner: what was asked is copied, nothing that was said or done about it since.
func (t *Task) AskAgain(qid, by string, now time.Time) (Question, error) {
	old := t.Question(qid)
	switch {
	case old == nil:
		return Question{}, errx.NotFound("there is no question " + qid + " on " + t.Key)
	case old.ClosedBy() == "":
		return Question{}, errx.Conflict("only a question that agents closed as no longer needed can be asked again")
	case t.AskedAgainAs(qid) != "":
		return Question{}, errx.Conflict(qid + " is asked again already, as " + t.AskedAgainAs(qid))
	case IsClosed(t.Status):
		return Question{}, errx.Conflict(t.Key + " is " + t.Status + ": open the task again first")
	case len(t.Questions) >= MaxQuestions:
		return Question{}, errx.Validation(fmt.Sprintf("a task holds at most %d questions", MaxQuestions))
	}
	return Question{
		ID: fmt.Sprintf("Q%d", t.QuestionSeq+1), AsksAgain: qid, AskedBy: by, AskedAt: now,
		Text: old.Text, Why: old.Why, Tried: old.Tried, Recommended: old.Recommended,
		OwnerHands: old.OwnerHands, Kind: old.Kind, MergePR: old.MergePR,
	}, nil
}
