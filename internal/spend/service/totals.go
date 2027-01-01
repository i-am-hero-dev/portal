package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/spend"
	"iamhero.dev/internal/spend/model"
	"iamhero.dev/pkg/tenant"
)

var _ spend.TotalReader = (*Totals)(nil)

// Totals implements spend.TotalReader. What the sessions cost comes from the
// rows the roll-up stores by hour: the tasks of one busy week have tens of
// thousands of answers, too many to price in a page request.
type Totals struct {
	runs     spend.RunCosts
	sessions agentevent.CoverageReader
	hours    spend.SessionHours
}

// NewTotals creates the reader.
func NewTotals(runs spend.RunCosts, sessions agentevent.CoverageReader, hours spend.SessionHours) *Totals {
	return &Totals{runs: runs, sessions: sessions, hours: hours}
}

// Totals is what each of the tasks cost: five queries however many tasks.
func (t *Totals) Totals(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]model.Total, error) {
	runs, err := t.runs.CostRuns(ctx, taskIDs)
	if err != nil {
		return nil, err
	}
	sessions, err := t.sessions.CoverageForTasks(ctx, taskIDs)
	if err != nil {
		return nil, fmt.Errorf("session coverage: %w", err)
	}
	hours, err := t.hours.SessionSums(ctx, taskIDs)
	if err != nil {
		return nil, err
	}
	mark, err := t.hours.Mark(ctx, kindSessions)
	if err != nil {
		return nil, err
	}
	out := make(map[bson.ObjectID]model.Total, len(taskIDs))
	for _, id := range taskIDs {
		s := sum(runs[id], sessions[id])
		if s.Empty() {
			continue
		}
		h, summed := hours[id]
		unread, failed := missing(s.Sessions.Uploads, &mark, tenant.Get(ctx))
		// No rows is a zero only when the roll-up has read the sessions. A task
		// with rows is not unknown just because its session goes on.
		partial := s.Partial() || h.UnpricedTokens > 0 || failed || (unread && !summed)
		out[id] = model.Total{USD: s.TotalUSD() + h.USD, Partial: partial}
	}
	return out, nil
}

// missing says whether the roll-up has not read the last upload of one of the
// sessions yet, and whether it could not sum one of them. The mark is shared
// by all tenants.
func missing(uploads map[string]time.Time, mark *model.Mark, tenantID string) (unread, failed bool) {
	for _, at := range uploads {
		unread = unread || at.After(mark.At)
	}
	for i := range mark.Failed {
		f := &mark.Failed[i]
		if f.Tenant != tenantID {
			continue
		}
		if _, ours := uploads[strings.TrimPrefix(f.Name, model.SessionSource)]; ours {
			return unread, true
		}
	}
	return unread, false
}
