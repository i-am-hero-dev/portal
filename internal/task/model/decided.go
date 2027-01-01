package model

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"iamhero.dev/pkg/markdown"
)

// TagDecided is the tag of a scenario that iamhero makes of an answer of the owner. It
// cannot be written by hand: ScenarioTags does not have it.
const TagDecided = "decided"

const maxDecidedName = 100 // of the question, in the name of its scenario

// ScenarioWrite is a new list of scenarios with what goes with it. It holds only while
// the revision of the stored list is Rev.
type ScenarioWrite struct {
	Rev  int
	List []Scenario
	Seq  int
	Log  []ScenarioChange
}

// Decided reports whether the scenario is an answer of the owner.
func (s *Scenario) Decided() bool { return s.Tag == TagDecided }

// OwnerDecided: the answer is the owner's and may say what the task asks for.
func (q *Question) OwnerDecided() bool {
	return q.decides() && slices.Contains([]string{AnswerOwn, AnswerRecommended, AnswerChat}, q.AnsweredWith)
}

// WithDecisions is what answers do to the scenarios of the task, nil when they do nothing.
// Each becomes a scenario with an id of its own, in place of
// the one from an earlier answer to the same question: what was reported on that says
// nothing about the new one. An answer that replaces another gives a write also when it is
// no decision of the owner: what it was checked against may not change before it is stored.
// The answers need not be on the task yet; by wrote them down.
func (t *Task) WithDecisions(answered []Question, byID, by string, at time.Time) *ScenarioWrite {
	w := &ScenarioWrite{Rev: t.ScenarioRev, List: slices.Clone(t.Scenarios), Seq: t.ScenarioSeq}
	replaces := false
	asked := append(slices.Clone(t.Questions), answered...)
	for i := range answered {
		q := &answered[i]
		replaces = replaces || q.Replaces != "" && q.AnsweredAt != nil
		if !q.OwnerDecided() {
			continue
		}
		first := firstAsked(asked, q.ID)
		w.List = slices.DeleteFunc(w.List, func(s Scenario) bool {
			old := s.Decided() && firstAsked(asked, s.Question) == first
			if old {
				w.Log = append(w.Log, ScenarioChange{ID: s.ID, Action: ScenarioRemoved, Before: s.Text, By: by, At: at, Question: s.Question})
			}
			return old
		})
		w.Seq++
		s := Scenario{ID: fmt.Sprintf("S%d", w.Seq), Text: decidedScenario(q), Tag: TagDecided, Question: q.ID, AuthorID: byID, AuthorName: by, CreatedAt: at, UpdatedAt: at}
		w.List = append(w.List, s)
		w.Log = append(w.Log, ScenarioChange{ID: s.ID, Action: ScenarioAdded, After: s.Text, By: by, At: at, Question: q.ID})
	}
	if len(w.Log) == 0 && !replaces {
		return nil
	}
	return w
}

// ReplacedBy is the id of the question whose answer stands in place of the one to q, ""
// when there is none. The decided scenario says which one it is; when the owner removed
// that, the newest answer, so that an older one does not come back into force.
func (t *Task) ReplacedBy(q *Question) string {
	if q.AnsweredAt == nil {
		return "" // it has no answer yet that another could replace
	}
	first := firstAsked(t.Questions, q.ID)
	for i := range t.Scenarios {
		if s := &t.Scenarios[i]; s.Decided() && s.Question != q.ID && firstAsked(t.Questions, s.Question) == first {
			return s.Question
		} else if s.Decided() && s.Question == q.ID {
			return ""
		}
	}
	var last *Question
	for i := range t.Questions {
		if o := &t.Questions[i]; o.OwnerDecided() && firstAsked(t.Questions, o.ID) == first && (last == nil || !o.AnsweredAt.Before(*last.AnsweredAt)) {
			last = o
		}
	}
	if last == nil || last.ID == q.ID {
		return ""
	}
	return last.ID
}

// OwnerDecidedOn reports whether the owner answered q or another question about the same
// decision.
func (t *Task) OwnerDecidedOn(q *Question) bool {
	first := firstAsked(t.Questions, q.ID)
	return slices.ContainsFunc(t.Questions, func(o Question) bool { //nolint:gocritic // at most 30 questions
		return o.OwnerDecided() && firstAsked(t.Questions, o.ID) == first
	})
}

// firstAsked follows Replaces to the question that was asked first. A question names
// only an older one, so this ends; the count is for a record that somebody broke.
func firstAsked(qs []Question, id string) string {
	for range qs {
		i := slices.IndexFunc(qs, func(q Question) bool { return q.ID == id }) //nolint:gocritic // at most 30 questions
		if i < 0 || qs[i].Replaces == "" {
			break
		}
		id = qs[i].Replaces
	}
	return id
}

// SameLines gives every line the same ending: a form of a browser sends another one than
// an agent.
func SameLines(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

func decidedScenario(q *Question) string {
	indent := func(s string) string { return "    " + strings.ReplaceAll(SameLines(s), "\n", "\n    ") }
	return "@" + TagDecided + "\nScenario: " + q.ID + " " + clip(oneLine(markdown.PlainText(q.Text)), maxDecidedName) +
		"\n  Given the question to the owner:\n" + indent(q.Text) + "\n  Then the work keeps to the answer:\n" + indent(q.Answer)
}
