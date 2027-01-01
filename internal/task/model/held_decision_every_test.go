package model

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
)

// Every history of up to four decision comments, with every pair of them recorded in a
// question: what a hold is tied to is the author's own, waits, and ends with the next word
// of the other model. A comment that starts with "Agree" is picked only when no proposal
// of the other model waited for it, and always when nothing of that model waited.
func TestDecisionOf_EveryShortHistory(t *testing.T) {
	const claude, codex = "t#s1", "t#codex-1"
	kinds := []struct{ author, body string }{
		{claude, "A or B?"}, {codex, "C or D?"},
		{claude, "Agree on a name: X or Y?"}, {codex, "Agree on a name: X or Y?"},
		{claude, "Agreed, I do A"}, {"alice", "Do B"}, {ReviewLimitAuthor, "Accept it?"},
	}
	say := func(author, body string) *Comment {
		c := &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: body, CreatedAt: tick()}
		if author == "alice" {
			c.AuthorType = string(actor.TypeUser)
		}
		return c
	}
	picked := 0
	check := func(said []*Comment, questions []Question) {
		var history []string
		for _, c := range said {
			history = append(history, c.AuthorID+": "+c.Body)
		}
		for author, other := range map[string]string{ModelClaude: codex, ModelCodex: claude} {
			c := DecisionOf(said, questions, author)
			if last := len(said) - 1; last >= 0 && CommentModel(said[last]) == author && said[last].Agrees() &&
				question.MatchString(said[last].Body) && !cited(questions, said[last].ID.Hex()) &&
				!slices.ContainsFunc(said[:last], func(p *Comment) bool {
					return CommentModel(p) != author && DecisionWaits(said[:last], questions, p.ID.Hex(), "")
				}) {
				require.Same(t, said[last], c, history)
			}
			if c == nil {
				continue
			}
			picked++
			id, at := c.ID.Hex(), slices.Index(said, c)
			require.Equal(t, author, CommentModel(c), history)
			require.NotEqual(t, ReviewLimitAuthor, c.AuthorID, history)
			require.Same(t, c, DecisionToHoldFor(said, questions, id, ""), history)
			require.True(t, DecisionWaits(said, questions, id, ""), history)
			require.False(t, DecisionWaits(append(slices.Clip(said), say(other, "X")), questions, id, ""), history)
			for _, p := range said[:at] {
				open := p.AuthorID != ReviewLimitAuthor && !p.Agrees() && CommentModel(p) != author && DecisionWaits(said[:at], questions, p.ID.Hex(), "")
				require.False(t, c.Agrees() && open, history)
			}
		}
	}
	var grow func(said []*Comment)
	grow = func(said []*Comment) {
		check(said, nil)
		for i := range said {
			for j := range i {
				check(said, []Question{{ID: "Q1", Answer: "A", Positions: []Position{{CommentID: said[j].ID.Hex()}, {CommentID: said[i].ID.Hex()}}}})
			}
		}
		if len(said) == 4 {
			return
		}
		for _, k := range kinds {
			grow(append(slices.Clip(said), say(k.author, k.body)))
		}
	}
	grow(nil)
	require.NotZero(t, picked)
}
