package temporal

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// drainBatch is how many marked tasks are read at once; a drain reads batch after batch
// for up to drainTime, so a backlog is not held to one batch a minute.
const drainBatch = 500

// drainTime is the time of a whole pass; a variable for the test of a slow batch.
var drainTime = 45 * time.Second

// drain asks for the epic of each marked task and clears the row only after Temporal
// took the signal, or when the epic is not finished. A row that failed stays for the
// next pass; one that was marked again meanwhile stays too (Done compares seq).
func (s *Sweep) drain(ctx context.Context) error {
	if s.Events.Pending == nil {
		return nil
	}
	// The time is for the whole pass, rows included: a slow batch ends at the deadline, and
	// the rows not reached stay for the next minute. That is no failure, so no retry.
	pass, cancel := context.WithTimeout(ctx, drainTime)
	defer cancel()
	for {
		full, err := s.drainBatch(pass)
		if pass.Err() != nil && ctx.Err() == nil {
			if err != nil { // not retried, but not hidden: a Temporal that hangs shows here
				logctx.L(ctx, s.Events.Log).Warn("epic QA drain ended at its deadline with errors", zap.Error(err))
			}
			return nil
		}
		// A batch with a failure stops the pass: its rows are behind the others now, and
		// the next batch would read them again.
		if err != nil || !full {
			return err
		}
	}
}

// drainBatch handles one batch and reports whether it was full.
func (s *Sweep) drainBatch(ctx context.Context) (bool, error) {
	rows, err := s.Events.Pending.List(ctx, drainBatch)
	if err != nil {
		return false, err
	}
	// Every write is inside the pass: a row not settled by its deadline stays marked and
	// is asked again next minute, which starts no second round for the same input.
	var errs []error
	for _, r := range rows {
		if ctx.Err() != nil {
			break // the deadline of the pass: the row stays marked
		}
		tctx := tenant.Set(ctx, r.TenantID)
		if err := s.Events.Ask(tctx, r.TenantID, []bson.ObjectID{r.TaskID}, r.Person); err != nil {
			if ctx.Err() != nil {
				break // cut off by the deadline: the row keeps its place in the queue
			}
			errs = append(errs, err, s.Events.Pending.Later(ctx, r, utc.Now()))
			continue
		}
		errs = append(errs, s.Events.Pending.Done(ctx, r))
	}
	return len(rows) == drainBatch, errors.Join(errs...)
}
