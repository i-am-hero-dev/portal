// Package service sums a task's spend from the runner and the stored
// spend of its sessions.
package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/spend"
	"iamhero.dev/internal/spend/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ spend.Reader = (*Service)(nil)

// Service implements spend.Reader. What the sessions cost comes from the rows
// the roll-up stores by hour: one long task has thousands of answers, too many
// to read in a request.
type Service struct {
	runs     spend.RunCosts
	sessions agentevent.CoverageReader
	hours    spend.TaskSessions
}

// New builds the service; all readers are required.
func New(runs spend.RunCosts, sessions agentevent.CoverageReader, hours spend.TaskSessions) (*Service, error) {
	if runs == nil || sessions == nil || hours == nil {
		return nil, errors.New("spend: run, session and hour readers are required")
	}
	return &Service{runs: runs, sessions: sessions, hours: hours}, nil
}

// ForTask sums the task's runs and its share of sessions: five small queries
// (run costs, intervals, sessions, mark, hour rows), however many runs,
// sessions and answers.
func (s *Service) ForTask(ctx context.Context, taskID bson.ObjectID) (*model.Spend, error) {
	ids := []bson.ObjectID{taskID}
	runs, err := s.runs.CostRuns(ctx, ids)
	if err != nil {
		return nil, err
	}
	covered, err := s.sessions.CoverageForTasks(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("session coverage: %w", err)
	}
	usage := covered[taskID]
	if len(usage.Uploads) > 0 {
		// The mark before the rows: the other way round, a session summed in
		// between would read as a known zero.
		mark, err := s.hours.Mark(ctx, kindSessions)
		if err != nil {
			return nil, err
		}
		rows, err := s.hours.TaskSessions(ctx, taskID)
		if err != nil {
			return nil, err
		}
		addSessions(&usage, rows, &mark, tenant.Get(ctx))
	}
	out := sum(runs[taskID], usage)
	addReviews(out, runs[taskID].Runs, utc.Now())
	return out, nil
}

// ReviewPrices implements spend.Reader.
func (s *Service) ReviewPrices(ctx context.Context, taskID bson.ObjectID) (map[string]model.ReviewPrice, error) {
	runs, err := s.runs.CostRuns(ctx, []bson.ObjectID{taskID})
	if err != nil {
		return nil, err
	}
	var out model.Spend
	addReviews(&out, runs[taskID].Runs, utc.Now())
	return out.ReviewPrices, nil
}

// addReviews sums the hosted reviews that were started on the day of now and
// notes the price of each one.
func addReviews(out *model.Spend, runs []*runnermodel.Run, now time.Time) {
	day := now.UTC().Truncate(24 * time.Hour)
	out.ReviewPrices = map[string]model.ReviewPrice{}
	for _, r := range runs {
		if !r.IsReview() {
			continue
		}
		c := r.Cost()
		if c.USD > 0 {
			out.ReviewPrices[r.ReviewerID()] = model.ReviewPrice{USD: c.USD, Floor: c.Unknown > 0}
		}
		if r.CreatedAt.Before(day) {
			continue
		}
		out.ReviewsToday.USD += c.USD
		out.ReviewsToday.Count++
		if c.Unknown > 0 {
			out.ReviewsToday.Unknown++
		}
	}
}

// addSessions fills the sums of usage from the stored rows of its sessions and
// counts the sessions the roll-up has not summed yet.
func addSessions(usage *eventmodel.TaskUsage, rows map[string]model.SessionSpend, mark *model.Mark, tenantID string) {
	var parts []eventmodel.ModelTokens
	for id, at := range usage.Uploads {
		row, summed := rows[id]
		parts = append(parts, row.Models...)
		// No rows is a zero only when the roll-up has read the session.
		unread, failed := missing(map[string]time.Time{id: at}, mark, tenantID)
		if row.Incomplete || failed || (unread && !summed && !usage.Idle[id]) {
			usage.Unsummed++
		}
	}
	usage.SetModels(parts)
}

// sum is the spend of one task from its runs and its session usage.
func sum(runs runnermodel.CostRuns, sessions eventmodel.TaskUsage) *model.Spend {
	out := &model.Spend{RunCount: len(runs.Runs), RunsCapped: runs.Capped, Sessions: sessions}
	for _, r := range runs.Runs {
		c := r.Cost()
		out.Runs.USD += c.USD
		out.Runs.Unknown += c.Unknown
		out.Runs.Models = runnermodel.AddModels(out.Runs.Models, c.Models)
		out.Runs.TokensUnknown += c.TokensUnknown
	}
	return out
}
