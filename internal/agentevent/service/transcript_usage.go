package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
)

var (
	_ agentevent.UsageReader    = (*TranscriptService)(nil)
	_ agentevent.CoverageReader = (*TranscriptService)(nil)
)

// UsageForTasks sums the tokens of each task's share of its sessions: two
// reads of intervals and one of the usage arrays without turns, however many tasks and
// sessions. A linked session with no transcript yet adds nothing
// and is not counted; one whose hook sent no usage is counted as unknown.
func (s *TranscriptService) UsageForTasks(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]model.TaskUsage, error) {
	return s.sumTasks(ctx, taskIDs, func(ids []string, ivs []model.Interval) ([]model.SessionUsage, error) {
		return s.cfg.Transcripts.UsageBySessions(ctx, ids, model.RangeOf(ivs))
	})
}

// CoverageForTasks is UsageForTasks without the answers: only Sessions,
// Unknown and Uploads are filled. A page that takes the sums from the stored spend by hour
// uses it, because a week of tasks has tens of thousands of answers.
func (s *TranscriptService) CoverageForTasks(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]model.TaskUsage, error) {
	return s.sumTasks(ctx, taskIDs, func(ids []string, _ []model.Interval) ([]model.SessionUsage, error) {
		return s.cfg.Transcripts.CoverageBySessions(ctx, ids)
	})
}

// sumTasks sums what read returns for the sessions of the tasks' intervals.
func (s *TranscriptService) sumTasks(ctx context.Context, taskIDs []bson.ObjectID,
	read func(sessionIDs []string, ivs []model.Interval) ([]model.SessionUsage, error),
) (map[bson.ObjectID]model.TaskUsage, error) {
	ivs, err := s.cfg.Intervals.SpendIntervals(ctx, taskIDs)
	if err != nil {
		return nil, fmt.Errorf("load task intervals: %w", err)
	}
	out := map[bson.ObjectID]model.TaskUsage{}
	if len(ivs) == 0 {
		return out, nil
	}
	byTask := map[bson.ObjectID][]model.Interval{}
	usage := map[string]*model.SessionUsage{}
	var ids []string
	for i := range ivs {
		iv := &ivs[i]
		byTask[iv.TaskID] = append(byTask[iv.TaskID], *iv)
		if _, seen := usage[iv.SessionID]; !seen {
			usage[iv.SessionID] = nil
			ids = append(ids, iv.SessionID)
		}
	}
	sess, err := read(ids, ivs)
	if err != nil {
		return nil, err
	}
	for i := range sess {
		usage[sess[i].SessionID] = &sess[i]
	}
	for id, mine := range byTask {
		out[id] = model.SumTaskUsage(sessionsOf(mine, usage), mine)
	}
	return out, nil
}

// sessionsOf returns the usage of the sessions the intervals name, once each,
// so a task is summed over its own sessions and not over everybody's.
func sessionsOf(ivs []model.Interval, usage map[string]*model.SessionUsage) []model.SessionUsage {
	var out []model.SessionUsage
	seen := map[string]bool{}
	for i := range ivs {
		sid := ivs[i].SessionID
		if u := usage[sid]; u != nil && !seen[sid] {
			seen[sid] = true
			out = append(out, *u)
		}
	}
	return out
}

// NewCoverage reads only which sessions the tasks had, for a caller that takes
// their price from the stored spend by hour and needs nothing else.
func NewCoverage(transcripts agentevent.TranscriptStorage, intervals agentevent.IntervalStorage) agentevent.CoverageReader {
	return &TranscriptService{cfg: TranscriptConfig{Transcripts: transcripts, Intervals: intervals}}
}
