package service

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// Page sizes of Turns.
const (
	DefaultPageTurns = 50
	MaxPageTurns     = 200
)

// SessionsForTask lists the sessions that worked on the task and have a
// transcript, newest first. A session that was bound to the task but never
// uploaded a transcript (no hook installed on that machine, no Stop yet) is
// not listed: there is nothing to read.
func (s *TranscriptService) SessionsForTask(ctx context.Context, taskID bson.ObjectID) ([]model.SessionSummary, error) {
	ivs, err := s.cfg.Intervals.IntervalsForTask(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("load task intervals: %w", err)
	}
	var ids []string
	seen := map[string]bool{}
	for _, iv := range ivs {
		if !seen[iv.SessionID] {
			seen[iv.SessionID] = true
			ids = append(ids, iv.SessionID)
		}
	}
	trs, err := s.cfg.Transcripts.TranscriptsBySessions(ctx, ids)
	if err != nil {
		return nil, err
	}
	sess, err := s.cfg.Transcripts.SessionsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	states := map[string]*model.Session{}
	for i := range sess {
		states[sess[i].SessionID] = &sess[i]
	}
	out := make([]model.SessionSummary, 0, len(trs))
	for i := range trs {
		t := &trs[i]
		share := model.SelectTurns(t.TurnTimes, model.TaskIntervals(ivs, taskID))
		out = append(out, s.summary(t, states[t.SessionID], len(share)))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastAt.After(out[j].LastAt) })
	return out, nil
}

// summary builds the row of one session; sess may be nil (no hook event
// was ever stored for it), which reads as idle.
func (s *TranscriptService) summary(t *model.Transcript, sess *model.Session, share int) model.SessionSummary {
	state := model.LivenessIdle
	if sess != nil {
		state = model.SessionState(sess, s.nowFn())
	}
	return model.SessionSummary{
		SessionID: t.SessionID, Machine: t.Machine, Cwd: t.Cwd,
		StartedAt: t.StartedAt, LastAt: t.LastAt,
		Turns: share, TotalTurns: len(t.TurnTimes), State: state,
	}
}

// Turns returns one page of a transcript.
//
// Access: a transcript has no owner of its own, it is reachable through the
// tasks the session worked on. With a task (TaskID/TaskKey) the session must
// have an interval on it; the task lookup applies tenant and area scope.
// Without one, the caller must be able to see at least one of the session's
// tasks. Everything else is "not found", never "forbidden", so a session id
// cannot be probed.
func (s *TranscriptService) Turns(ctx context.Context, q *model.TurnsQuery) (*model.TurnsPage, error) {
	ivs, err := s.cfg.Intervals.IntervalsForSession(ctx, q.SessionID)
	if err != nil {
		return nil, fmt.Errorf("load session intervals: %w", err)
	}
	scope, err := s.scopeOf(ctx, q, ivs)
	if err != nil {
		return nil, err
	}
	tr, err := s.cfg.Transcripts.FindTranscript(ctx, q.SessionID)
	if errors.Is(err, agentevent.ErrTranscriptNotFound) {
		return nil, errx.NotFound("session transcript not found")
	}
	if err != nil {
		return nil, err
	}
	idx := allIndexes(len(tr.TurnTimes))
	// An area-limited caller never gets the whole session, whatever ?whole=1
	// says: the session may have worked on tasks outside their areas, and
	// those turns are not theirs to read (HERO-264).
	if scope != nil && (!q.Whole || areascope.From(ctx) != nil) {
		idx = model.SelectTurns(tr.TurnTimes, scope)
	}
	start, end := pageBounds(len(idx), q.Offset, q.Limit)
	turns, err := s.readIndexes(ctx, q.SessionID, idx[start:end])
	if err != nil {
		return nil, err
	}
	sess, err := s.cfg.Transcripts.SessionsByIDs(ctx, []string{q.SessionID})
	if err != nil {
		return nil, err
	}
	var st *model.Session
	if len(sess) > 0 {
		st = &sess[0]
	}
	page := &model.TurnsPage{Session: s.summary(tr, st, len(idx)), Turns: turns, Total: len(idx), Offset: start}
	if end < len(idx) {
		page.Next = end
	}
	return page, nil
}

// scopeOf checks access and returns the intervals that bound the page: the
// task's intervals, or nil for "the whole session".
func (s *TranscriptService) scopeOf(ctx context.Context, q *model.TurnsQuery, ivs []model.Interval) ([]model.Interval, error) {
	taskID := q.TaskID
	if q.TaskKey != "" {
		t, err := s.cfg.Tasks.GetByKey(ctx, q.TaskKey)
		if err != nil {
			return nil, err
		}
		taskID = &t.ID
	}
	if taskID != nil {
		own := model.TaskIntervals(ivs, *taskID)
		if len(own) == 0 {
			return nil, errx.NotFound("session transcript not found")
		}
		return own, nil
	}
	// No task given: some task of the session must be visible to the caller.
	// An unrestricted caller then reads the whole session; an area-limited one
	// only the intervals of the tasks they can see (HERO-264).
	visible := map[string]bool{}
	tried := map[string]bool{}
	for _, iv := range ivs {
		if tried[iv.TaskKey] {
			continue
		}
		tried[iv.TaskKey] = true
		if _, err := s.cfg.Tasks.GetByKey(ctx, iv.TaskKey); err == nil {
			visible[iv.TaskKey] = true
		}
	}
	if len(visible) == 0 {
		return nil, errx.NotFound("session transcript not found")
	}
	if areascope.From(ctx) == nil {
		return nil, nil
	}
	var own []model.Interval
	for _, iv := range ivs {
		if visible[iv.TaskKey] {
			own = append(own, iv)
		}
	}
	return own, nil
}

// readIndexes loads the turns at the given (ascending) indexes, one
// $slice read per run of consecutive indexes; a task's share of a session is
// usually one run, or a few when the task was claimed more than once.
func (s *TranscriptService) readIndexes(ctx context.Context, sessionID string, idx []int) ([]model.Turn, error) {
	var out []model.Turn
	for i := 0; i < len(idx); {
		j := i
		for j+1 < len(idx) && idx[j+1] == idx[j]+1 {
			j++
		}
		part, err := s.cfg.Transcripts.TurnsRange(ctx, sessionID, idx[i], j-i+1)
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
		i = j + 1
	}
	return out, nil
}

func allIndexes(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

// pageBounds clamps offset and limit to [0, total] and the page-size caps.
func pageBounds(total, offset, limit int) (start, end int) {
	if limit <= 0 {
		limit = DefaultPageTurns
	}
	limit = min(limit, MaxPageTurns)
	start = min(max(offset, 0), total)
	return start, min(start+limit, total)
}
