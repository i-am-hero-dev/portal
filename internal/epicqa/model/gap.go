package model

import (
	"cmp"
	"fmt"
	"strings"

	taskmodel "iamhero.dev/internal/task/model"
)

// WithDecisions gives every open gap the question that asked about it (Question.Gap), once
// the owner answered. An answer that two models agreed on settles none.
func WithDecisions(open []Finding, epic *taskmodel.Task) []Finding {
	for i := range open {
		if open[i].Kind == KindGap {
			open[i].Decided = decidedBy(epic, open[i].Key)
		}
	}
	return open
}

// Decided reports whether the owner answered the question about the gap with the key.
func Decided(epic *taskmodel.Task, key string) bool { return decidedBy(epic, key) != "" }

func decidedBy(epic *taskmodel.Task, key string) string {
	for i := range epic.Questions {
		if q := &epic.Questions[i]; q.Gap == key && epic.OwnerDecidedOn(q) {
			return cmp.Or(epic.ReplacedBy(q), q.ID)
		}
	}
	return ""
}

// ask checks what a finding asks the owner: a gap brings its question with a proposed
// answer, and nothing else has one.
func (f *Finding) ask() error {
	f.Question, f.Proposal = strings.TrimSpace(f.Question), strings.TrimSpace(f.Proposal)
	for _, t := range [][2]string{{"question", f.Question}, {"proposal", f.Proposal}} {
		if f.Kind != KindGap {
			if t[1] != "" {
				return fmt.Errorf("%s: only a gap has one, this is a %s", t[0], f.Kind)
			}
			continue
		}
		if err := within(t[0], t[1], maxShort); err != nil {
			return fmt.Errorf("a gap: %w", err)
		}
	}
	return nil
}
