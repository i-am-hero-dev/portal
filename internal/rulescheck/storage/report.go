package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/rulescheck"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// Report stores what rn says under its lease.
func (s *Mongo) Report(ctx context.Context, rn *model.Runner, id bson.ObjectID, r *proto.RulesReport, now time.Time) error {
	job := bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: rn.TenantID}}
	leased := append(bson.D{{Key: "runnerID", Value: rn.ID}, {Key: "lease", Value: r.Lease}}, job...)
	answer := &rulescheck.Answer{RunnerID: rn.ID, Lease: r.Lease, State: r.State, Findings: r.Findings, Reason: r.Reason}
	// a report after the silence limit comes too late, whether or not anybody looked since
	if err := s.expire(ctx, job, now); err != nil {
		return err
	}
	switch r.State {
	case proto.RulesRunning:
		return s.change(ctx, append(leased, given), bson.D{{Key: "$set", Value: bson.D{{Key: fieldState, Value: proto.RulesRunning}, {Key: "beatAt", Value: now}}}})
	case proto.RulesWaiting: // given back before it started: not a try
		return s.change(ctx, append(leased, bson.E{Key: fieldState, Value: proto.RulesLeased}), bson.D{
			{Key: "$set", Value: bson.D{{Key: fieldState, Value: proto.RulesWaiting}}},
			{Key: "$inc", Value: bson.D{{Key: fieldTries, Value: -1}}},
		})
	case proto.RulesError:
		ended, err := s.fail(ctx, append(leased, given), r.Reason, answer, now)
		if err != nil || ended > 0 { // counted now, whoever takes the job next
			return err
		}
		return s.stored(ctx, job, answer)
	}
	set := bson.D{{Key: fieldState, Value: r.State}, {Key: "findings", Value: r.Findings}, {Key: "answered", Value: answer}, {Key: "endedAt", Value: now}}
	res, err := s.col.UpdateOne(ctx, append(leased, given), bson.D{{Key: "$set", Value: set}})
	if err != nil {
		return fmt.Errorf("store the outcome of a code-rules check: %w", err)
	}
	if res.MatchedCount == 0 {
		return s.stored(ctx, job, answer)
	}
	return nil
}

// change is an update that only the holder of the lease gets.
func (s *Mongo) change(ctx context.Context, filter, update bson.D) error {
	res, err := s.col.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("store the report of a code-rules check: %w", err)
	}
	if res.MatchedCount == 0 {
		return rulescheck.ErrNotYours
	}
	return nil
}

// stored: the job has exactly this answer under its current lease, from this report or an earlier one.
func (s *Mongo) stored(ctx context.Context, job bson.D, a *rulescheck.Answer) error {
	n, err := s.col.CountDocuments(ctx, append(append(bson.D{}, job...),
		bson.E{Key: "lease", Value: a.Lease},
		bson.E{Key: "answered.runnerID", Value: a.RunnerID}, bson.E{Key: "answered.lease", Value: a.Lease},
		bson.E{Key: "answered.state", Value: a.State}, bson.E{Key: "answered.findings", Value: a.Findings},
		bson.E{Key: "answered.reason", Value: a.Reason}))
	if err != nil {
		return fmt.Errorf("read the answer of a code-rules check: %w", err)
	}
	if n == 0 {
		return rulescheck.ErrNotYours
	}
	return nil
}
