package model

import (
	"strings"
	"unicode"
)

const (
	// maxPositionChars cuts a position shown in a question; the whole comment
	// stays on the task.
	maxPositionChars = 700
	maxModelChars    = 60
	// MaxOwnerHandsChars bounds what a question says only the owner can give.
	MaxOwnerHandsChars = 300
)

// A Position is what one model said about a decision, copied from its comment
// when the question was asked, so that the owner reads both sides in one place.
type Position struct {
	CommentID string `bson:"commentID" json:"commentID"`
	Model     string `bson:"model"     json:"model"` // as the asker named it
	Text      string `bson:"text"      json:"text"`
	Cut       bool   `bson:"cut,omitempty" json:"cut,omitempty"` // Text is only the start of the comment
}

// NewPosition copies the position that comment c holds.
func NewPosition(c *Comment, by string) Position {
	name, _ := start(strings.TrimSpace(by), maxModelChars)
	text, short := start(strings.TrimSpace(c.Body), maxPositionChars)
	return Position{CommentID: c.ID.Hex(), Model: name, Text: text, Cut: short}
}

// start returns at most n characters of s and whether that is not all. It cuts
// between words: half an address would be a link to somewhere else. Text without
// any space is cut at n.
func start(s string, n int) (string, bool) {
	r := []rune(s)
	if len(r) <= n {
		return s, false
	}
	for i := n; i > 0; i-- {
		if unicode.IsSpace(r[i]) {
			return strings.TrimSpace(string(r[:i])) + " …", true
		}
	}
	return string(r[:n]) + "…", true
}

// Models names who took the last two positions of q, "" when it has none. Those before
// them are of an earlier disagreement.
func (q *Question) Models() string {
	last := q.Positions[max(0, len(q.Positions)-2):]
	names := make([]string, len(last))
	for i := range last {
		names[i] = last[i].Model
	}
	return strings.Join(names, " and ")
}

// OwnersStep is the open question that waits for what only the owner can give on a task
// whose work was handed over: nobody takes it further before the answer. Nil: there is none, or
// the work goes on beside it.
func (t *Task) OwnersStep() *Question {
	if t.WorkStatus() != StatusReview {
		return nil
	}
	for i := range t.Questions {
		if q := &t.Questions[i]; q.Open() && q.OwnerHands != "" {
			return q
		}
	}
	return nil
}
