package storage

import (
	"context"
	"slices"
	"time"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// sessionTail reads the newest events that make n lines. A message in pieces
// that is longer than one read is completed from its beginning: the page knows
// a message by its first piece.
func (s *SessionStore) sessionTail(ctx context.Context, run *model.Run, n int, now time.Time, ceiling int64, page *model.SessionPage) error {
	if n <= 0 {
		return nil
	}
	r := tailReader{coll: s.coll, now: now, cursor: page.Cursor, rows: tailRows{run: run, n: n}}
	cut, err := r.back(ctx, ceiling, maxTail)
	for err == nil && cut && r.rows.endsInPiece() {
		if ceiling, err = r.complete(ctx); err != nil {
			break
		}
		if len(r.rows.list) >= maxTail {
			// What stands before a very long message is still on the page.
			cut, err = r.back(ctx, ceiling, len(r.rows.list)+maxBefore)
			break
		}
		cut, err = r.back(ctx, ceiling, maxTail)
	}
	if err != nil {
		return err
	}
	page.Cut = cut
	slices.Reverse(r.rows.list)
	page.Rows = r.rows.list
	page.Missing = missingEvents(page.Rows, r.covered)
	return nil
}

// cover includes positions discarded by Source deduplication. Older sparse
// batches recorded only a gap bit, so use their actual retained positions.
func (b *sessionBatch) cover(dst []int64) []int64 {
	if len(b.Positions) > 0 {
		return append(dst, b.Positions...)
	}
	if b.Gap || b.First == 0 || b.Confirmed-b.First >= proto.MaxSessionEvents {
		for _, ev := range b.Events {
			dst = append(dst, ev.Seq)
		}
		return append(dst, b.Confirmed)
	}
	for i := b.First; i < b.Confirmed; i++ {
		dst = append(dst, i)
	}
	return append(dst, b.Confirmed)
}

// Combine overlapping ranges before declaring a hole. Later replays can
// cover missing positions below the highest confirmed cursor.
func missingEvents(rows []model.SessionEvent, covered []int64) map[int64][]model.MissingEvents {
	if len(rows) < 2 {
		return nil
	}
	slices.Sort(covered)
	missing := map[int64][]model.MissingEvents{}
	prev := rows[0].Seq
	i := 1
	for _, seq := range covered {
		if seq <= prev {
			continue
		}
		for i < len(rows) && rows[i].Seq < seq {
			i++
		}
		if i == len(rows) {
			break
		}
		if seq-prev > 1 {
			key := rows[i].Seq
			missing[key] = append(missing[key], model.MissingEvents{First: prev + 1, Last: seq - 1})
		}
		prev = seq
	}
	return missing
}
