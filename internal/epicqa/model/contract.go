// Package model holds a QA round of an epic: the contract it is checked against, who
// walks the app, and what was found.
package model

import (
	"cmp"
	"slices"

	taskmodel "iamhero.dev/internal/task/model"
)

// Kinds of a contract line.
const (
	ItemDescription = "description"
	ItemDecision    = "decision"
	ItemScenario    = "scenario"
)

// Item is one line of the contract.
type Item struct {
	// ID is "description", the id of a scenario (S1) or question (Q1), or the id of the
	// comment that settled a decision.
	ID   string `bson:"id"   json:"id"`
	Kind string `bson:"kind" json:"kind"`
	Text string `bson:"text" json:"text"`
}

// Child is a subtask as it was when the round started.
type Child struct {
	Key string `bson:"key"`
	// Moves is Task.Round: it grows with each move, so a subtask that was reopened and
	// is done again shows.
	Moves int `bson:"moves"`
}

// Contract is what the epic promised, frozen at the start of the round.
type Contract struct {
	Items    []Item  `bson:"items"`
	Children []Child `bson:"children"`
}

// Freeze reads the contract: the description, the decisions and the scenarios of the
// epic. Reports and reviews are no part of it. subs are its subtasks, comments those of
// the epic, the oldest first.
func Freeze(epic *taskmodel.Task, comments []*taskmodel.Comment, subs []*taskmodel.Task) Contract {
	c := Contract{Items: []Item{{ID: ItemDescription, Kind: ItemDescription, Text: epic.Title + "\n\n" + epic.Description}}}
	c.Items = append(c.Items, decisions(epic, comments)...)
	for i := range epic.Scenarios {
		c.Items = append(c.Items, Item{ID: epic.Scenarios[i].ID, Kind: ItemScenario, Text: epic.Scenarios[i].Text})
	}
	for _, s := range Counted(subs) {
		c.Children = append(c.Children, Child{Key: s.Key, Moves: s.Round()})
	}
	slices.SortFunc(c.Children, func(a, b Child) int { return cmp.Compare(a.Key, b.Key) })
	return c
}

// decisions are the answered questions, and what was settled in comments alone.
func decisions(epic *taskmodel.Task, comments []*taskmodel.Comment) []Item {
	questions := epic.Questions
	replaced, cited := map[string]bool{}, map[string]bool{}
	for i := range questions {
		if questions[i].Answer == "" || questions[i].AnsweredWith == taskmodel.AnswerMoot {
			continue
		}
		replaced[questions[i].Replaces] = true
		for _, p := range questions[i].Positions {
			cited[p.CommentID] = true
		}
	}
	var out []Item
	for i := range questions {
		q := &questions[i]
		if q.Answer == "" || q.AnsweredWith == taskmodel.AnswerMoot || replaced[q.ID] {
			continue
		}
		out = append(out, Item{ID: q.ID, Kind: ItemDecision, Text: q.Text + "\nAnswer: " + q.Answer})
	}
	for _, d := range taskmodel.CurrentDecisions(comments, questions, epic.Prompts()) {
		if slices.ContainsFunc(d.Said, func(c *taskmodel.Comment) bool { return cited[c.ID.Hex()] }) {
			continue // the question says it
		}
		text := ""
		for i, c := range d.Said {
			if i > 0 {
				text += "\n\n"
			}
			text += c.Body
		}
		out = append(out, Item{ID: d.Said[len(d.Said)-1].ID.Hex(), Kind: ItemDecision, Text: text})
	}
	return out
}

// Counted are the subtasks that belong to the epic: a cancelled one does not.
func Counted(subs []*taskmodel.Task) []*taskmodel.Task {
	return slices.DeleteFunc(slices.Clone(subs), func(s *taskmodel.Task) bool { return s.Status == taskmodel.StatusCancelled })
}

// Same reports whether nothing of the contract changed and no subtask moved.
func (c *Contract) Same(o *Contract) bool {
	other := func(it Item) bool { return !slices.Contains(o.Items, it) }
	return len(c.Items) == len(o.Items) && !slices.ContainsFunc(c.Items, other) && slices.Equal(c.Children, o.Children)
}

// Has reports whether the contract has the line.
func (c *Contract) Has(id string) bool {
	return slices.ContainsFunc(c.Items, func(it Item) bool { return it.ID == id })
}
