package service

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Runner leases: one background runner per machine pulls the messages of
// every session it serves in one request, writes each into its session and
// reports what happened per message. Unlike the older pull channels it does
// not ack on hand-over: a message is only off the queue once the runner says
// the write succeeded.
const (
	// MaxLeaseSessions bounds one lease request.
	MaxLeaseSessions = 50
	// leasePerScope caps the messages leased per session or task per call.
	leasePerScope = maxPending
	// DefaultLeaseTTL is how long a runner holds a message it did not settle;
	// after it the message is free again (the runner died before sending).
	DefaultLeaseTTL = 60 * time.Second
	maxLeaseTTL     = 5 * time.Minute
)

// runnerIDFormat: the runner names itself (a per-process id), so one token
// running two runners still gets separate leases.
var runnerIDFormat = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// Leased is one message handed to a runner with the session it is for.
type Leased struct {
	SessionID string
	Message   agentmsg.Message
}

// LeaseForSessions reserves the pending messages of the given sessions for
// the runner: each session's direct messages and the messages of the task
// it is bound to. Unknown sessions and tasks outside the token's areas give
// nothing. The poll also counts as each session's channel heartbeat, so the
// Sessions page offers sending to them. machine is the runner's X-Machine
// label: a session whose newest event came from another machine is not
// leased, so one session id seen on two machines is served by the machine
// that really runs it, not by whoever polls first. An empty label (old
// runner) skips the check.
func (s *Service) LeaseForSessions(ctx context.Context, runnerID, machine string, sessionIDs []string, ttl time.Duration) ([]Leased, error) {
	owner, err := leaseOwner(ctx, runnerID)
	if err != nil {
		return nil, err
	}
	if len(sessionIDs) == 0 || len(sessionIDs) > MaxLeaseSessions {
		return nil, errx.Validation("session_ids must list 1 to 50 sessions")
	}
	if ttl <= 0 || ttl > maxLeaseTTL {
		ttl = DefaultLeaseTTL
	}
	now := s.now()
	ids := make([]string, 0, len(sessionIDs))
	seen := map[string]bool{}
	for _, sid := range sessionIDs {
		sid = strings.TrimSpace(sid)
		if sid != "" && len(sid) <= maxSessionIDLen && !seen[sid] {
			ids = append(ids, sid)
			seen[sid] = true
		}
	}
	scopes, err := s.leaseScopes(ctx, ids, machine)
	if err != nil {
		return nil, err
	}
	msgs, err := s.cfg.Storage.LeaseMany(ctx, scopes, owner, now.Add(ttl), now, leasePerScope)
	if err != nil {
		return nil, err
	}
	msgs = s.stillTheirs(ctx, msgs)
	out := make([]Leased, 0, len(msgs))
	for i := range msgs {
		out = append(out, Leased{SessionID: msgs[i].LeaseSession, Message: msgs[i]})
	}
	return out, nil
}

// Resolve all session bindings before checking task visibility. Shared task
// queues go to the first eligible session in the runner's request order.
func (s *Service) leaseScopes(ctx context.Context, ids []string, machine string) ([]agentmsg.LeaseScope, error) {
	if s.cfg.Sessions == nil {
		return nil, errors.New("agentmsg: sessions are not configured")
	}
	sessions, err := s.leaseSessions(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*eventmodel.Session, len(sessions))
	var bound []bson.ObjectID
	for i := range sessions {
		sess := &sessions[i]
		if machine != "" && sess.Machine != "" && sess.Machine != machine {
			continue
		}
		byID[sess.SessionID] = sess
		if sess.Bound() {
			bound = append(bound, *sess.TaskID)
		}
	}
	visible, err := s.visibleTasks(ctx, bound)
	if err != nil {
		return nil, err
	}
	scopes := make([]agentmsg.LeaseScope, 0, len(ids)+len(bound))
	for _, sid := range ids {
		sess := byID[sid]
		if sess == nil {
			continue
		}
		scopes = append(scopes, agentmsg.LeaseScope{SessionID: sid, For: sid})
		if sess.Bound() && visible[*sess.TaskID] {
			scopes = append(scopes, agentmsg.LeaseScope{TaskID: *sess.TaskID, For: sid})
			delete(visible, *sess.TaskID)
		}
	}
	return scopes, nil
}

func (s *Service) leaseSessions(ctx context.Context, ids []string) ([]eventmodel.Session, error) {
	if batch, ok := s.cfg.Sessions.(interface {
		SessionsByIDs(context.Context, []string) ([]eventmodel.Session, error)
	}); ok {
		return batch.SessionsByIDs(ctx, ids)
	}
	var out []eventmodel.Session
	for _, id := range ids {
		sess, err := s.cfg.Sessions.FindSession(ctx, id)
		if errors.Is(err, agentevent.ErrSessionNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, *sess)
	}
	return out, nil
}

func (s *Service) visibleTasks(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]bool, error) {
	if batch, ok := s.cfg.Tasks.(interface {
		FindVisibleIDs(context.Context, []bson.ObjectID) (map[bson.ObjectID]bool, error)
	}); ok {
		return batch.FindVisibleIDs(ctx, ids)
	}
	visible := map[bson.ObjectID]bool{}
	for _, id := range ids {
		if _, err := s.cfg.Tasks.FindByID(ctx, id); err != nil {
			var xe *errx.Error
			if errors.As(err, &xe) && xe.Kind() == errx.KindNotFound {
				continue
			}
			return nil, err
		}
		visible[id] = true
	}
	return visible, nil
}

// SettleResult is the answer for one reported message.
type SettleResult struct {
	ID string
	// OK is false when the runner does not hold the message (lease ran
	// out and another consumer took it, or an unknown id).
	OK bool
}

// Settle applies the runner's outcomes. Bad ids or outcomes fail the whole
// request before anything changes.
func (s *Service) Settle(ctx context.Context, runnerID string, ids []string, outcomes []string) ([]SettleResult, error) {
	owner, err := leaseOwner(ctx, runnerID)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 || len(ids) != len(outcomes) || len(ids) > MaxLeaseSessions*leasePerScope {
		return nil, errx.Validation("results must list 1 to 1000 messages, each with an outcome")
	}
	oids := make([]bson.ObjectID, len(ids))
	for i, id := range ids {
		oid, idErr := bson.ObjectIDFromHex(id)
		if idErr != nil {
			return nil, errx.Validation("invalid message id " + id)
		}
		switch outcomes[i] {
		case agentmsg.OutcomeDelivered, agentmsg.OutcomeFailed, agentmsg.OutcomeUncertain:
		default:
			return nil, errx.Validation("outcome must be delivered, failed or uncertain")
		}
		oids[i] = oid
	}
	at := s.now()
	out := make([]SettleResult, len(ids))
	for i := range oids {
		ok, err := s.cfg.Storage.Settle(ctx, owner, oids[i], outcomes[i], at)
		if err != nil {
			return nil, err
		}
		out[i] = SettleResult{ID: ids[i], OK: ok}
	}
	return out, nil
}

// leaseOwner ties a lease to the calling token and the runner process, so
// one token cannot settle another's leases.
func leaseOwner(ctx context.Context, runnerID string) (string, error) {
	if !runnerIDFormat.MatchString(runnerID) {
		return "", errx.Validation("runner_id must be 1-64 letters, digits, dot, dash or underscore")
	}
	who := actor.FromContext(ctx, tenant.Get(ctx))
	if who.ID == "" {
		return "", errx.Unauthorized("a token is required")
	}
	return who.ID + "/" + runnerID, nil
}
