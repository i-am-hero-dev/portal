package storage

import (
	"cmp"
	"slices"

	"iamhero.dev/internal/runner/model"
)

const (
	// maxTail bounds the events read for one page before a message is completed.
	maxTail = 2000
	// longMessage: a message with more pieces is read on from its beginning.
	longMessage = 500
	// maxMessage is how many pieces from the beginning of a message are read,
	// some 15,000 characters.
	maxMessage = 3000
	// maxBefore bounds the events read before a message that had to be completed.
	maxBefore = 200
	// tailBatch is for the events after the first few: only a session in
	// pieces needs them, and its events are small.
	tailBatch = 1000
)

// tailRows keeps the newest events that make n lines, newest first.
type tailRows struct {
	run   *model.Run
	n     int
	list  []model.SessionEvent
	lines int
	full  bool // an older line was left out
	// pieces counts those of the oldest message.
	pieces int
}

func (t *tailRows) oldest() int64 {
	if len(t.list) == 0 {
		return 0
	}
	return t.list[len(t.list)-1].Seq
}

func (t *tailRows) add(e *model.SessionEvent) {
	i, known := slices.BinarySearchFunc(t.list, e.Seq, func(r model.SessionEvent, seq int64) int { return cmp.Compare(seq, r.Seq) })
	if known {
		return
	}
	last := i == len(t.list)
	t.list = slices.Insert(t.list, i, *e)
	if !last { // a replay filled a hole: the lines around it changed
		t.lines, t.pieces, i = 0, 0, 0
	}
	for ; i < len(t.list); i++ {
		if !t.startsLine(i) {
			t.pieces++
			continue
		}
		t.pieces = 0
		if t.lines == t.n {
			t.list, t.full = t.list[:i], true
			return
		}
		t.lines++
	}
}

func (t *tailRows) startsLine(i int) bool {
	e := &t.list[i]
	if e.Quiet() {
		return false
	}
	return i == 0 || !e.Piece(t.run) || !t.list[i-1].Piece(t.run)
}

func (t *tailRows) endsInPiece() bool {
	return len(t.list) > 0 && t.list[len(t.list)-1].Piece(t.run)
}

// skipToNewestPiece leaves only the newest piece of the oldest message and
// returns its position.
func (t *tailRows) skipToNewestPiece() int64 {
	i := len(t.list) - 1
	for i > 0 && t.list[i-1].Piece(t.run) {
		i--
	}
	t.list = t.list[:i+1]
	t.list[i].Skipped = true
	return t.list[i].Seq
}
