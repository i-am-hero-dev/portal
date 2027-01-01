package service

import (
	"context"
	"encoding/hex"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/secretmark"
	"iamhero.dev/pkg/utc"
)

// ApprovalStore compares and writes on the same fenced run document.
type ApprovalStore interface {
	Exchange(context.Context, *model.Run, *proto.ApprovalExchange) (proto.ApprovalReply, error)
	Answer(context.Context, *model.Run, *model.ApprovalRecord) (bool, error)
	Settle(context.Context, *model.Run, *model.ApprovalRecord) (bool, error)
	Judged(context.Context, *model.Run, *model.ApprovalRecord) (bool, error)
	ApprovalEvents(context.Context, *model.Run, []string) (map[string][]model.SessionEvent, error)
}

// SessionApprovals relays tool requests between a paired runner, the
// project's rules and the person who answers the rest.
type SessionApprovals struct {
	Runs  runner.RunStorage
	Store ApprovalStore
	// Tasks applies the person's area limits before an answer.
	Tasks Tasks
	// Rules reads the project's approval rules; nil = the project has none.
	Rules interface {
		ForTask(ctx context.Context, taskID string) (*model.RunDefault, error)
	}
	// Repos are the confirmed repos of a project; optional.
	Repos func(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	// Audit copies each decision to the account's audit log; optional. The
	// record on the run is the one written atomically with the decision.
	Audit interface {
		Insert(context.Context, *auditmodel.Audit)
	}
	// Notify refreshes open session pages; optional.
	Notify interface{ SessionChanged(tenantID, taskID string) }
}

func (s SessionApprovals) Exchange(ctx context.Context, rn *model.Runner, id string, q *proto.ApprovalExchange) (proto.ApprovalReply, error) {
	var empty proto.ApprovalReply
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return empty, runner.ErrRunNotFound
	}
	r, err := s.Runs.Get(ctx, rn.TenantID, oid)
	if err != nil {
		return empty, err
	}
	if r.TaskStop && r.RunnerID != nil && *r.RunnerID == rn.ID && r.SessionID == q.Session && q.Op == proto.ApprovalSync && runner.CheckLease(ctx, r) == nil {
		return empty, nil
	}
	if r.RunnerID == nil || *r.RunnerID != rn.ID || !mayExchange(r, q.Op) || r.CancelRequested || q.Session == "" || q.Session != r.SessionID {
		return empty, runner.ErrRunNotFound
	}
	if r.LeaseEpoch <= 0 || runner.CheckLease(ctx, r) != nil {
		return empty, runner.ErrStaleEpoch
	}
	if !validExchange(q) {
		return empty, errx.Validation("invalid approval exchange")
	}
	if r.Danger && (q.Op == proto.ApprovalRules || q.Op == proto.ApprovalSync) {
		return dangerAnswers(q), nil
	}
	var answered *model.ApprovalRecord // stored: nothing after it may report the answer as failed
	switch q.Op {
	case proto.ApprovalRules:
		rules, e := s.projectRules(ctx, r)
		if e != nil {
			return empty, e
		}
		return s.rulesReply(ctx, r, rules)
	case proto.ApprovalSettle:
		return empty, s.settleByRule(ctx, r, q)
	case proto.ApprovalJudge:
		return empty, s.settleByJudge(ctx, r, q)
	case proto.ApprovalAnswer:
		rec := &model.ApprovalRecord{Handle: q.Handle, Decision: q.Decision, Via: model.ApprovedOnRunner, ActorID: rn.ID.Hex(), Device: rn.Name}
		if err = s.answer(ctx, r, rec); err != nil {
			return empty, err
		}
		answered = rec
		q = &proto.ApprovalExchange{Op: proto.ApprovalList, Session: q.Session}
	case proto.ApprovalSync:
		now := utc.Now()
		for i := range q.Pending {
			q.Pending[i].Since = now // of a new one; the store keeps that of a known one
			q.Pending[i].Reason = secretmark.Mask(q.Pending[i].Reason, r.SecretMarks)
		}
		if err = s.refuseUnanswered(ctx, r, now); err != nil {
			return empty, err
		}
	}
	reply, err := s.Store.Exchange(ctx, r, q)
	// The runner repeats an unchanged set while it waits; that is not news.
	if err == nil && q.Op == proto.ApprovalSync && !slices.Equal(r.PendingApprovals(), reply.Pending) {
		s.changed(r)
	}
	if err != nil && answered != nil {
		logctx.L(ctx, zap.L()).Warn("approval answered, list not read", zap.String("run", r.ID.Hex()), zap.Error(err))
		reply, err = proto.ApprovalReply{Pending: decidedBy(r, answered)}, nil
	}
	if err != nil {
		return reply, err
	}
	explain(r, reply.Pending)
	return reply, nil
}

// decidedBy is the pending list of r as read, with the stored answer on it.
func decidedBy(r *model.Run, rec *model.ApprovalRecord) []model.SessionApproval {
	pending := slices.Clone(r.PendingApprovals())
	for i := range pending {
		if pending[i].Handle == rec.Handle {
			pending[i].Decision, pending[i].Via = rec.Decision, rec.Via
		}
	}
	return pending
}

// refuseUnanswered refuses what waited too long for a person. It runs before
// every sync and before every answer, so no timer is needed: the runner asks
// again and again while it waits, and an answer that comes too late finds the
// request denied, also when the runner did not ask since.
func (s SessionApprovals) refuseUnanswered(ctx context.Context, r *model.Run, now time.Time) error {
	for _, a := range r.Unanswered(now) {
		rec := &model.ApprovalRecord{Handle: a.Handle, Tool: a.Tool, Decision: model.Deny, Via: model.RefusedUnanswered, At: now}
		won, err := s.Store.Answer(ctx, r, rec)
		if err != nil {
			return err
		}
		if won {
			s.recorded(ctx, r, rec)
		}
	}
	return nil
}

// explain adds what the agent is told to the requests nobody answered. Who decided is on the
// request; the log of r speaks only for one that an older hub decided.
func explain(r *model.Run, pending []model.SessionApproval) {
	for i := range pending {
		a := &pending[i]
		via := a.Via
		if old := r.SettledApproval(a.Handle); via == "" && old != nil {
			via = old.Via
		}
		if via == model.RefusedUnanswered {
			a.Message = r.UnansweredText()
		}
	}
}

func (s SessionApprovals) changed(r *model.Run) {
	if s.Notify != nil {
		s.Notify.SessionChanged(r.TenantID, r.TaskID.Hex())
	}
}

func validHandle(v string) bool {
	_, err := hex.DecodeString(v)
	return len(v) == 64 && err == nil
}

func validExchange(q *proto.ApprovalExchange) bool {
	switch q.Op {
	case proto.ApprovalSync:
		if len(q.Pending) > 64 || q.Handle != "" || q.Decision != "" {
			return false
		}
		seen := map[string]bool{}
		for i := range q.Pending {
			a := &q.Pending[i]
			if a.Request == "" || len(a.Request) > 256 || a.Tool == "" || len(a.Tool) > 256 || a.Decision != "" || !validHandle(a.Handle) || seen[a.Handle] || seen[a.Request] || len(a.Reason) > maxJudgeReason {
				return false
			}
			seen[a.Handle], seen[a.Request] = true, true
		}
		return true
	case proto.ApprovalSettle:
		return len(q.Pending) == 0 && validHandle(q.Handle) && (q.Decision == proto.Allow || q.Decision == proto.Deny) && q.Tool != "" && len(q.Tool) <= 256 && q.Rule != ""
	case proto.ApprovalJudge:
		return validJudgement(q)
	case proto.ApprovalList, proto.ApprovalRules:
		return len(q.Pending) == 0 && q.Handle == "" && q.Decision == ""
	case proto.ApprovalAnswer:
		return len(q.Pending) == 0 && validHandle(q.Handle) && (q.Decision == proto.Allow || q.Decision == proto.Deny)
	}
	return false
}
