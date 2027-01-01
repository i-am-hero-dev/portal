package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestCurrentDecisions(t *testing.T) {
	minute := 0
	say := func(byType, by, body string) *Comment {
		minute++
		return &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: byType, AuthorName: by, Body: body, CreatedAt: time.Unix(int64(60*minute), 0)}
	}
	claude := func(body string) *Comment { return say("agent", "claude", body) }
	agree := func() *Comment { return say("agent", "Codex", "Agree") }
	owner := func(body string) *Comment { return say("user", "", body) }

	for name, c := range map[string]struct {
		comments []*Comment
		want     [][]string // per topic: the bodies, then what they replaced after "|"
	}{
		"the owner changes their mind twice, beside another topic": {
			[]*Comment{claude("## Colour\nblue"), agree(), claude("## Old prices\nkeep"), agree(), owner("Drop them"), owner("No, keep them")},
			[][]string{{"No, keep them", "|", "Agree", "Drop them"}, {"## Colour\nblue", "Agree"}},
		},
		"the same heading written otherwise": {
			[]*Comment{claude("**Decision (PM): old prices.** keep"), agree(), claude("## Colour\nblue"), agree(), claude("### Old  Prices\ndrop"), agree()},
			[][]string{{"### Old  Prices\ndrop", "Agree", "|", "Agree"}, {"## Colour\nblue", "Agree"}},
		},
		"the owner answers a proposal": {
			[]*Comment{claude("Keep or drop? Keep."), owner("drop")},
			[][]string{{"Keep or drop? Keep.", "drop"}},
		},
		"the owner opens a topic with a heading": {
			[]*Comment{owner("# Colour\nblue"), owner("# Size\nbig")},
			[][]string{{"# Size\nbig"}, {"# Colour\nblue"}},
		},
		"only the label is bold, and one of the topics is changed": {
			[]*Comment{owner("**Decision:** Colour\nblue"), owner("**Decision:** Size\nbig"), owner("**Decision:** Colour\ngreen")},
			[][]string{{"**Decision:** Colour\ngreen", "|", "**Decision:** Colour\nblue"}, {"**Decision:** Size\nbig"}},
		},
		"a label without any topic": {
			[]*Comment{owner("**Decision:**"), owner("## Decision")},
			[][]string{{"## Decision"}, {"**Decision:**"}},
		},
		"not settled, and written by iamhero": {
			[]*Comment{say("system", "", "sent back 4 times"), claude("nobody answered")},
			[][]string{},
		},
	} {
		got := CurrentDecisions(c.comments, nil, nil)
		shown := make([][]string, 0, len(got))
		for _, d := range got {
			var row []string
			for _, s := range d.Said {
				row = append(row, s.Body)
			}
			if len(d.Replaced) > 0 {
				row = append(row, "|")
			}
			for _, s := range d.Replaced {
				row = append(row, s.Body)
			}
			shown = append(shown, row)
		}
		assert.Equal(t, c.want, shown, name)
	}

	gone := owner("taken back")
	at := time.Unix(1, 0)
	gone.DeletedAt = &at
	require.Empty(t, CurrentDecisions([]*Comment{gone}, nil, nil))
}

func TestDecisionTopic(t *testing.T) {
	for body, want := range map[string]string{
		"**Decision:** Colour\nblue":      "colour",
		"**Decision**: Colour":            "colour",
		"**Decision: Colour.** blue":      "colour",
		"**Рішення (PM):** **Colour**":    "colour",
		"Decision: Colour\nblue":          "colour",
		"## Decision\n\nColour":           "colour",
		"## Decision (PM): Colour":        "colour",
		"Decision, 28 Dec: Colour":        "colour",
		"# Colour:":                       "colour",
		"## Decision log format\nkeep it": "decision log format",
		"**Decision:**":                   "",
	} {
		topic, headed := decisionTopic(body)
		assert.Equal(t, want, topic, body)
		assert.True(t, headed, body)
	}
	topic, headed := decisionTopic("No, keep them")
	assert.Equal(t, "no, keep them", topic)
	assert.False(t, headed)
}
