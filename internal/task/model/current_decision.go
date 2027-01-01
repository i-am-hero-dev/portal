package model

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"iamhero.dev/pkg/actor"
)

// CurrentDecision is what was decided last on one topic.
type CurrentDecision struct {
	// Said are its comments, the oldest first; the last one agrees, or is a person's word.
	Said []*Comment
	// Replaced are the last comments of the earlier decisions on the topic, the oldest first.
	Replaced []*Comment
}

// CurrentDecisions are the settled decisions of a task, one per topic, the one
// decided last first. Two models settled them (SettledDecisions), or a person did.
// comments are those of one task, the oldest first.
//
// The topic is the heading a decision starts with or what follows its label
// "Decision:", else its first line. A person rarely writes either: such a word goes on with the topic decided just before
// it. That can be wrong, so what it replaces is named and never lost.
func CurrentDecisions(comments []*Comment, questions []Question, prompts Prompts) []CurrentDecision {
	all := SettledDecisions(comments, questions, prompts)
	for i, c := range comments {
		if c.Type != CommentDecision || !byPerson(c) || c.DeletedAt != nil || c.MergedFrom != "" {
			continue
		}
		said := []*Comment{c}
		if open := OpenDecision(comments[:i], questions, prompts); open != nil {
			said = []*Comment{open, c} // it is the answer to that one
		}
		all = append(all, said)
	}
	last := func(said []*Comment) *Comment { return said[len(said)-1] }
	slices.SortStableFunc(all, func(a, b []*Comment) int {
		return cmp.Or(last(a).CreatedAt.Compare(last(b).CreatedAt), cmp.Compare(last(a).ID.Hex(), last(b).ID.Hex()))
	})

	byTopic, topic := map[string]CurrentDecision{}, ""
	var order []string // the topics, the one decided last at the end
	for _, said := range all {
		name, headed := decisionTopic(said[0].Body)
		if name == "" {
			name = said[0].ID.Hex() // nothing to compare: a topic of its own
		}
		if headed || topic == "" || !byPerson(said[0]) {
			topic = name
		}
		d := byTopic[topic]
		if d.Said != nil {
			d.Replaced = append(d.Replaced, last(d.Said))
		}
		d.Said = said
		byTopic[topic] = d
		order = append(slices.DeleteFunc(order, func(t string) bool { return t == topic }), topic)
	}
	out := make([]CurrentDecision, 0, len(order))
	for _, t := range slices.Backward(order) {
		out = append(out, byTopic[t])
	}
	return out
}

func byPerson(c *Comment) bool {
	return c.AuthorType == "" || c.AuthorType == string(actor.TypeUser)
}

var (
	// boldStart is the bold text a line starts with, and the rest of the line.
	boldStart = regexp.MustCompile(`^\*\*(.+?)\*\*(.*)$`)
	// decisionWord is a label that names no topic: "Decision (PM):", or that word alone.
	decisionWord = regexp.MustCompile(`^(decision|рішення)([^:]*:|\s*(\([^)]*\))?$)`)
)

// decisionTopic is the first line of a decision without its markup and label, and
// whether it names the topic: it is a heading (# or bold) or has the label. After a
// label alone the topic is what follows it. Empty when there is no such text.
func decisionTopic(body string) (topic string, headed bool) {
	for line := range strings.Lines(body) {
		line = strings.TrimSpace(line)
		parts := []string{line}
		if bold := boldStart.FindStringSubmatch(line); bold != nil {
			parts, headed = bold[1:], true
		}
		headed = headed || strings.HasPrefix(line, "#")
		for _, part := range parts {
			text := plainTopic(part)
			headed = headed || decisionWord.MatchString(text)
			name := strings.TrimRight(plainTopic(decisionWord.ReplaceAllString(text, "")), ": ")
			if name != "" {
				return name, headed
			}
		}
	}
	return "", headed
}

// plainTopic is s in lower case without markup and the punctuation around it.
func plainTopic(s string) string {
	s = strings.TrimLeft(strings.ToLower(s), "#*_: \t")
	return strings.Join(strings.Fields(strings.TrimRight(s, "#*_.;!? \t")), " ")
}
