package service

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

type CommandStore interface {
	Commands(context.Context, *model.Run, *proto.CommandRequest) (proto.CommandReply, error)
	// SentCommands lists what people sent, oldest first; open is false until
	// the runner has opened the command list.
	SentCommands(context.Context, *model.Run) (sent []proto.SessionCommand, open bool, err error)
}

// SessionCommands is the durable queue of messages to a kept session.
type SessionCommands struct {
	Runs  runner.RunStorage
	Store CommandStore
	// The rest serves people: who may see the task, whether the machine is
	// online, the audit trail, and the push that redraws open pages.
	Tasks   Tasks
	Runners interface {
		FindByID(context.Context, bson.ObjectID) (*model.Runner, error)
	}
	Audit interface {
		Insert(context.Context, *auditmodel.Audit)
	}
	Notify interface{ SessionChanged(tenantID, taskID string) }
	// Idle is told when a session that stays waits for its next message; nil = nobody is.
	Idle func(ctx context.Context, run *model.Run)
	// Place is told when a session that stays begins or ends to wait for a free
	// place on its computer; nil = nobody is.
	Place func(run *model.Run)
}

func (s SessionCommands) Exchange(ctx context.Context, rn *model.Runner, id string, q *proto.CommandRequest) (proto.CommandReply, error) {
	var empty proto.CommandReply
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return empty, runner.ErrRunNotFound
	}
	r, err := s.Runs.Get(ctx, rn.TenantID, oid)
	if err != nil {
		return empty, err
	}
	if r.Pipeline == model.CodexPipeline {
		return empty, errx.Conflict("keeper commands unsupported for Codex")
	}
	if r.RunnerID == nil || *r.RunnerID != rn.ID || !r.KeeperSession || r.State != model.RunRunning || r.CancelRequested || q.Session == "" || r.SessionID != q.Session {
		return empty, runner.ErrRunNotFound
	}
	if r.LeaseEpoch <= 0 || runner.CheckLease(ctx, r) != nil {
		return empty, runner.ErrStaleEpoch
	}
	if !validCommand(q) {
		return empty, errx.Validation("invalid session command")
	}
	if (q.Op == proto.CommandClose || q.Op == proto.CommandStart) && q.Goal > 0 {
		// A task that was closed or given to someone else a moment ago: its
		// stop may not have reached the run yet.
		due, e := s.Runs.HostedStopDue(ctx, r)
		if e != nil {
			return empty, e
		}
		if due {
			q.Goal = 0
		}
	}
	reply, err := s.Store.Commands(ctx, r, q)
	if err == nil && (reply.Grant || q.Op == proto.CommandOpen || q.Op == proto.CommandReceipt || q.Op == proto.CommandResume || q.Op == proto.CommandClose || q.Op == proto.CommandStart) {
		s.changed(r)
	}
	if err == nil && s.Place != nil && placeChanges(r, q, reply.Full, utc.Now()) {
		s.Place(r)
	}
	if err == nil && q.Op == proto.CommandIdle && reply.Grant && s.Idle != nil {
		s.Idle(ctx, r)
	}
	return reply, err
}

// placeChanges: with the word just noted (full) the tick of r waits for a place, and
// before it did not, or no more after a silence; or it is the receipt of a tick that
// waited for one. The words in between say nothing new.
func placeChanges(r *model.Run, q *proto.CommandRequest, full bool, now time.Time) bool {
	if r.Orchestrator == nil || r.Orchestrator.Tick == nil {
		return false
	}
	t := r.Orchestrator.Tick
	if full {
		_, before := r.WaitsForPlace(now)
		job, tick := *r.Orchestrator, *t
		tick.FullAt, job.Tick = &now, &tick
		_, after := (&model.Run{State: r.State, CancelRequested: r.CancelRequested, Orchestrator: &job}).WaitsForPlace(now)
		return after && !before
	}
	return q.Op == proto.CommandReceipt && q.ID == t.ID.Hex() && t.FullAt != nil && t.TakenAt == nil
}

func validCommand(q *proto.CommandRequest) bool {
	if len(q.ID) > 128 || len(q.Keeper) > 128 || len(q.Text) > 32<<10 || len(q.Read) > proto.MaxRead {
		return false
	}
	switch q.Op {
	case proto.CommandOpen:
		return q.Keeper != ""
	case proto.CommandPeek, proto.CommandPending, proto.CommandNext, proto.CommandClose:
		return true
	case proto.CommandIdle:
		return q.Seq > 0
	case proto.CommandCancel, proto.CommandStatus:
		return q.ID != ""
	case proto.CommandReceipt, proto.CommandResume, proto.CommandStart:
		return q.ID != "" && q.Keeper != ""
	case proto.CommandEnqueue:
		if q.ID == "" || q.Expires.IsZero() {
			return false
		}
		switch q.Kind {
		case proto.CommandInterrupt:
			return q.Text == ""
		case "message", "steer", "continue":
			return q.Text != ""
		}
	}
	return false
}
