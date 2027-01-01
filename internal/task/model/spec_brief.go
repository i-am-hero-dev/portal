package model

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// specLine is the most that one line of the brief takes, and specShort the least
	// that is worth quoting: the rest is counted.
	specLine  = 600
	specShort = 60
	specAsk   = "The commit had a back, and the text of the task changed after it. Judge the commit by the task as it is now: " +
		"a point that the task does not ask for any more is no point, one that still holds is a point again. " +
		"A point stays when only whoever did the work took it out of the task, without an answer of the owner or two models that agreed.\n"
	specChanges = "\nChanged since:\n"
	specPoints  = "\nPoints of that back:\n"
)

// answeredBy says whose answer it is.
var answeredBy = map[string]string{
	AnswerAgreed: "two models agreed", AnswerChat: "an agent wrote down what the owner said", AnswerRecommended: "the owner", AnswerOwn: "the owner",
}

// Brief tells the reviewer of the same commit what to judge, in at most limit characters.
// The changes and the points share the room: neither pushes the other out.
func (c *SpecChange) Brief(limit int) string {
	room := limit - utf8.RuneCountInString(specAsk+specChanges+specPoints)
	changes, points := c.changeLines(), c.pointLines()
	half := room / 2
	forPoints := min(roomFor(points, specLine), max(half, room-roomFor(changes, specLine)))
	return clip(strings.TrimRight(specAsk+specChanges+fit(changes, room-forPoints)+specPoints+fit(points, forPoints), "\n"), limit)
}

// changeLines have first what the task does not show any more: a cut takes the end.
func (c *SpecChange) changeLines() []string {
	var out, added []string
	tell := func(who, what, before, after string) {
		ch := changeOf(before, after)
		out = append(append(out, "- "+who+":"), ch.gone...)
		for _, s := range ch.came {
			added = append(added, "- added to "+what+": "+s)
		}
	}
	for i := range c.Answers {
		q := &c.Answers[i]
		out = append(out, fmt.Sprintf("- %s was answered (%s): %s The question: %s", q.ID, cmp.Or(answeredBy[q.AnsweredWith], "by whom is not known"), oneLine(q.Answer), oneLine(q.Text)))
	}
	if len(c.Edits) > 0 {
		first, last := c.Edits[0], c.Edits[0]
		by := make([]string, 0, len(c.Edits))
		for _, e := range c.Edits { // newest first
			if !e.ChangedAt.After(first.ChangedAt) {
				first = e
			}
			if e.ChangedAt.After(last.ChangedAt) {
				last = e
			}
			by = append(by, oneLine(e.AuthorName)+" ("+e.AuthorType+")")
		}
		slices.Sort(by)
		tell("the description was edited by "+strings.Join(slices.Compact(by), ", "), "the description", first.Previous, last.Current)
	}
	for i := range c.Scenarios {
		s := &c.Scenarios[i]
		tell(s.ID+" was "+s.Action+" by "+oneLine(s.By), s.ID, s.Before, s.After)
	}
	return append(out, added...)
}

// pointLines have the blockers first.
func (c *SpecChange) pointLines() []string {
	points := slices.Clone(c.Back.Review.Points)
	slices.SortStableFunc(points, func(a, b ReviewPoint) int {
		switch {
		case a.sendsBack() == b.sendsBack():
			return 0
		case a.sendsBack():
			return -1
		}
		return 1
	})
	out := make([]string, 0, len(points))
	for _, p := range points {
		out = append(out, "- ["+p.Severity+"] "+oneLine(p.What))
	}
	return out
}

// roomFor is what lines take when none has more than most characters.
func roomFor(lines []string, most int) int {
	n := 0
	for _, l := range lines {
		n += min(most, utf8.RuneCountInString(l)) + 1
	}
	return n
}

// fit writes lines into room characters. Only the long ones are cut, all to the same
// length; when that leaves too little of them, the last lines are counted instead.
func fit(lines []string, room int) string {
	for n := min(len(lines), room/2); n > 0; n-- {
		note := ""
		if n < len(lines) {
			note = fmt.Sprintf("- and %d more that did not fit here\n", len(lines)-n)
		}
		if roomFor(lines[:n], specShort)+len(note) > room {
			continue
		}
		most := specLine
		for roomFor(lines[:n], most)+len(note) > room {
			most--
		}
		var b strings.Builder
		for _, l := range lines[:n] {
			b.WriteString(clip(l, most) + "\n")
		}
		return b.String() + note
	}
	return ""
}

// clip cuts s to at most limit characters.
func clip(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	if limit < 1 {
		return ""
	}
	return string(r[:limit-1]) + "…"
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
