package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/errx"
)

func TestMayEnd(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	access := Question{ID: "Q1", OwnerHands: "the yes", Kind: KindAccess}
	of := func(change func(q *Question)) Question { q := access; change(&q); return q }
	kind := func(k string) Question { return of(func(q *Question) { q.Kind = k }) }
	type row struct {
		q     Question
		named string
		want  errx.Kind
	}
	rows := map[string]row{
		"without a kind":      {kind(""), "", errx.KindForbidden},
		"the caller names it": {kind(""), KindAccess, errx.KindForbidden},
		"without owner_hands": {of(func(q *Question) { q.OwnerHands = "" }), "", errx.KindForbidden},
		"without owner_hands, named access": {
			of(func(q *Question) { q.OwnerHands = "" }), KindAccess, errx.KindForbidden,
		},
		"blank owner_hands":      {of(func(q *Question) { q.OwnerHands = " \n" }), "", errx.KindForbidden},
		"named another kind":     {access, KindInstall, errx.KindValidation},
		"approves commits":       {of(func(q *Question) { q.Commits = []string{"a1b2c3d4"} }), "", errx.KindForbidden},
		"publishes":              {of(func(q *Question) { q.Publish = &Publish{} }), "", errx.KindForbidden},
		"is being sorted":        {of(func(q *Question) { q.Triage = &QuestionTriage{State: TriagePending} }), "", errx.KindConflict},
		"went back to its asker": {of(func(q *Question) { q.Triage = &QuestionTriage{State: TriageReturned} }), "", errx.KindConflict},
		"answered":               {of(func(q *Question) { q.AnsweredAt = &at }), "", errx.KindConflict},
	}
	for _, k := range append(append([]string{}, OwnerKinds...), AgreedKinds...) {
		if k != KindAccess {
			rows["of kind "+k] = row{kind(k), "", errx.KindForbidden}
			rows["of kind "+k+", named access"] = row{kind(k), KindAccess, errx.KindForbidden}
		}
	}
	for name, c := range rows {
		t.Run(name, func(t *testing.T) {
			var refused *errx.Error
			require.ErrorAs(t, c.q.MayEnd(c.named), &refused)
			assert.Equal(t, c.want, refused.Kind())
		})
	}
	require.NoError(t, access.MayEnd(""))
	require.NoError(t, access.MayEnd(KindAccess))
}

func TestQuestion_ClosedBy(t *testing.T) {
	pair := []Position{{Model: "Old"}, {Model: "Claude Opus"}, {Model: "GPT Codex"}}
	assert.Equal(t, "closed as no longer needed by Claude Opus and GPT Codex", (&Question{AnsweredWith: AnswerMoot, RecordedBy: "a", Positions: pair}).ClosedBy())
	assert.Empty(t, (&Question{AnsweredWith: AnswerMoot, Positions: pair}).ClosedBy(), "the system closed it")
	assert.Empty(t, (&Question{AnsweredWith: AnswerAgreed, RecordedBy: "a", Positions: pair}).ClosedBy())
}
