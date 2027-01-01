package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// An answer counts as stored only when the read shows what this write would have stored.
func TestSettleQuestions_AnUnconfirmedWriteStaysUncertain(t *testing.T) {
	both := []model.Position{{CommentID: "a", Model: "Claude"}, {CommentID: "b", Model: "Codex"}}
	for name, other := range map[string]func(q *model.Question){
		"the read comes before the write": nil,
		"other comments agree":            func(q *model.Question) { q.Positions = both[:1] },
		"another kind":                    func(q *model.Question) { q.Kind = model.KindAccount },
		"another recorder":                func(q *model.Question) { q.RecordedBy = "somebody" },
		"another time": func(q *model.Question) {
			at := q.AnsweredAt.Add(time.Millisecond)
			q.AnsweredAt = &at
		},
	} {
		t.Run(name, func(t *testing.T) {
			mem := &brokenMem{late: "Q2", other: other}
			svc, ctx, _ := toldWorld(t, mem)
			_, err := svc.SettleQuestions(ctx, mem.t.ID.Hex(), []task.QuestionSettled{
				{QuestionID: "Q1", Answer: "Red", Positions: both}, {QuestionID: "Q2", Answer: "Red", Positions: both},
			})
			require.ErrorIs(t, err, errBroken)
			require.ErrorContains(t, err, "1 of 2 answers are stored, up to Q1: whether Q2 is stored is not known")
		})
	}
}
