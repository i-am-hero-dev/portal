package service

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/task"
)

// A reviewer gets at most so many findings of earlier reviews, and so many bytes of them.
const (
	maxPastPoints = 20
	maxPastBytes  = 6000
	maxPastLine   = 700
)

// PastFinder finds what earlier reviews said about some files.
type PastFinder interface {
	FindPastPoints(ctx context.Context, q *task.PastQuery) ([]task.PastPoint, error)
}

// SetPastPoints lets hosted reviews get such findings; without it they get none.
func (s *Runs) SetPastPoints(f PastFinder) { s.past = f }

// PastPoints are what earlier reviews of other tasks found on the files that a hosted
// review of the runner reads, one line each, the newest first. Half of the tasks get only
// their number. It stores nothing: the runner reports what the prompt of its review has.
func (s *Runs) PastPoints(ctx context.Context, rn *model.Runner, runID string, q *proto.PastPointsRequest) (*proto.PastPointsReply, error) {
	if s.past == nil {
		return nil, runner.ErrRunNotFound
	}
	r, err := s.reviewHeldBy(ctx, rn, runID)
	if err != nil {
		return nil, err
	}
	found, err := s.past.FindPastPoints(ctx, &task.PastQuery{ProjectID: r.CommitReview.ProjectID, NotTask: r.TaskID, Repo: q.Repo, Files: q.Files[:min(len(q.Files), proto.MaxPastFiles)], Limit: maxPastPoints})
	if err != nil {
		return nil, err
	}
	// The run may have gone to another runner meanwhile.
	if _, err = s.reviewHeldBy(ctx, rn, runID); err != nil {
		return nil, err
	}
	lines := pastLines(found)
	reply := &proto.PastPointsReply{Points: lines, Found: len(lines)}
	if !model.GetsPast(r.TaskID) {
		reply.Points = nil
	}
	return reply, nil
}

// reviewHeldBy is the live review of a commit that the runner holds under its lease.
func (s *Runs) reviewHeldBy(ctx context.Context, rn *model.Runner, runID string) (*model.Run, error) {
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil {
		return nil, runner.ErrRunNotFound
	}
	r, err := s.cfg.Runs.Get(ctx, rn.TenantID, id)
	if err != nil {
		return nil, err
	}
	if err = runner.CheckLease(ctx, r); err != nil {
		return nil, err
	}
	if c := r.CommitReview; c == nil || c.SHA == "" || r.RunnerID == nil || *r.RunnerID != rn.ID || !model.IsLive(r.State) {
		return nil, runner.ErrRunNotFound
	}
	return r, nil
}

// pastLines are the findings that fit.
func pastLines(found []task.PastPoint) []string {
	var out []string
	size := 0
	for i := range found {
		p := &found[i]
		line := p.TaskKey
		if p.SHA != "" {
			line += " at " + p.SHA[:min(8, len(p.SHA))]
		}
		line += " (" + p.At.UTC().Format(time.DateOnly) + "): " + pointLine(p.Point)
		if len(line) > maxPastLine {
			cut := maxPastLine
			for !utf8.RuneStart(line[cut]) {
				cut--
			}
			line = strings.TrimSpace(line[:cut]) + "…"
		}
		if size += len(line); size > maxPastBytes {
			break
		}
		out = append(out, line)
	}
	return out
}
