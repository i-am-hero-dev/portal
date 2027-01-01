package service

import (
	"cmp"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"iamhero.dev/internal/orchestrator/model"
)

// The text of a letter in a run, and the order that letters are counted and taken in.

// asStored orders letters as Events.Letters reads them: by the stored millisecond, then id.
func asStored(a, b model.Event) int { //nolint:gocritic // the signature of SortFunc
	return cmp.Or(a.At.Truncate(time.Millisecond).Compare(b.At.Truncate(time.Millisecond)), strings.Compare(a.Detail, b.Detail))
}

// entryOf is the line of a letter in the block.
func entryOf(e *model.Event) string {
	from := ""
	if e.SessionID != "" {
		from = plainSession(e.SessionID)
	}
	return quoted(struct {
		ID   string `json:"id"`
		From string `json:"from,omitempty"`
		By   string `json:"by"`
		Text string `json:"text"`
	}{e.Detail, from, firstRunes(e.By, maxMailName), e.Text}) + "\n"
}

// quoted is s as JSON: on one line, so that nothing in it can pass for a part of the message
// around it.
func quoted(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(errors.New("orchestrator: a string has no JSON")) // strings and structs of them always have
	}
	return string(b)
}
