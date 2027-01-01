package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// DangerPolicy is what a start needs to know about danger mode. The run
// defaults service implements it.
type DangerPolicy interface {
	// DangerDefault reports whether the project turned danger mode on.
	DangerDefault(ctx context.Context, projectID bson.ObjectID) (bool, error)
	// DangerReady refuses when no machine that may take the run knows danger
	// mode: an older one would start it with approvals.
	DangerReady(ctx context.Context, pin *bson.ObjectID) error
	// DangerUsed writes to the account's audit that one run started in danger
	// mode, or without it although the project has it on.
	DangerUsed(ctx context.Context, r *model.Run)
}

// SetDefaults enables everything a project's run defaults decide at a start:
// the repo, the pipeline and danger mode.
func (s *Runs) SetDefaults(d *RunDefaults) {
	s.repoDefaults, s.pipelines, s.danger = d, d, d
}

// personOnly lets only a signed-in person turn approvals off: an API token may
// be in the hands of the very agent the approvals hold back.
func personOnly(ctx context.Context) error {
	if actor.Person(ctx) == "" || areascope.From(ctx) != nil {
		return errx.Forbidden("only a signed-in member without an area limit can turn on danger mode")
	}
	return nil
}

// applyDanger settles danger mode for a run that is being queued: the choice
// of this start, else the project's default. A run that cannot have it is
// refused, never started with approvals instead.
func (s *Runs) applyDanger(ctx context.Context, projectID bson.ObjectID, r *model.Run) error {
	c, from := r.DangerChoice, "this run"
	byProject := false
	// A test run has no agent, so the project's default says nothing about it.
	if s.danger != nil && r.Mode != model.ModeTest && c.Value != model.DangerNever {
		var err error
		if byProject, err = s.danger.DangerDefault(ctx, projectID); err != nil {
			return err
		}
	}
	switch c.Value {
	case model.DangerNever:
		return nil
	case model.DangerOff:
		// A standard run is the same either way, so nothing was overridden.
		r.DangerChoice.Overrides = byProject && !model.SandboxAllowed(r.Mode, r.Pipeline)
		return nil
	case model.DangerOn:
		if err := personOnly(ctx); err != nil {
			return err
		}
	case "":
		if !byProject {
			return nil
		}
		from = "project default"
	default:
		return errx.Validation("unknown danger mode choice " + c.Value)
	}
	if why := model.DangerBlock(r.Mode, r.Pipeline); why != "" {
		if from == "project default" {
			why += ". It is on for this project: choose \"ask first\" for this start, or turn it off in Settings → Runners"
		}
		return errx.Validation("not started: " + why)
	}
	if model.SandboxAllowed(r.Mode, r.Pipeline) {
		return nil // everything is allowed there already, see SandboxAllowed
	}
	if s.danger == nil {
		return errx.Validation("not started: danger mode is not enabled on this hub")
	}
	if err := s.danger.DangerReady(ctx, r.PinnedRunnerID); err != nil {
		return err
	}
	r.Danger = true
	r.ApprovalLog = []model.ApprovalRecord{{
		Tool: "every tool", Decision: model.Allow, Via: model.ApprovedByDanger, Rule: from,
		ActorID: actor.Person(ctx), IP: c.IP, Device: c.Device, At: s.timeFn(),
	}}
	return nil
}

// dangerAnswers allows what the agent still asks in danger mode. Nothing is
// stored, so no card appears. A question has no yes: the agent goes on without.
func dangerAnswers(q *proto.ApprovalExchange) proto.ApprovalReply {
	var out proto.ApprovalReply
	if q.Op != proto.ApprovalSync {
		return out
	}
	for _, p := range q.Pending {
		p.Decision = model.Allow
		if p.Tool == model.QuestionTool {
			p.Decision = model.Deny
		}
		out.Pending = append(out.Pending, p)
	}
	return out
}

// DangerDefault implements DangerPolicy.
func (d *RunDefaults) DangerDefault(ctx context.Context, projectID bson.ObjectID) (bool, error) {
	row, err := d.ForProject(ctx, projectID)
	if err != nil {
		return false, fmt.Errorf("project danger mode: %w", err)
	}
	return row != nil && row.Danger, nil
}

// DangerReady implements DangerPolicy.
func (d *RunDefaults) DangerReady(ctx context.Context, pin *bson.ObjectID) error {
	rs, err := d.runners.List(ctx)
	if err != nil {
		return fmt.Errorf("list runners: %w", err)
	}
	for _, r := range rs {
		if r.RevokedAt == nil && r.Status.Danger && (pin == nil || r.ID == *pin) {
			return nil
		}
	}
	if pin != nil {
		return errx.Validation("not started: that machine does not know danger mode yet; update iamhero on it")
	}
	return errx.Validation("not started: none of your machines knows danger mode yet; update iamhero on one")
}

// Auditor is the account's audit log.
type Auditor interface {
	Insert(ctx context.Context, a *auditmodel.Audit)
}

// SetAudit makes changes of danger mode part of the account's audit log.
func (d *RunDefaults) SetAudit(a Auditor) { d.audit = a }

// dangerChange is the audit value of danger mode: what, and from where.
type dangerChange struct {
	Danger     bool   `bson:"danger" json:"danger"`
	ProjectKey string `bson:"projectKey,omitempty" json:"projectKey,omitempty"`
	TaskKey    string `bson:"taskKey,omitempty" json:"taskKey,omitempty"`
	IP         string `bson:"ip,omitempty" json:"ip,omitempty"`
	Device     string `bson:"device,omitempty" json:"device,omitempty"`
}

// DangerUsed implements DangerPolicy.
func (d *RunDefaults) DangerUsed(ctx context.Context, r *model.Run) {
	var from any
	if r.DangerChoice.Overrides {
		from = dangerChange{Danger: true}
	}
	d.auditDanger(ctx, r.ID.Hex(), from, dangerChange{Danger: r.Danger, TaskKey: r.TaskKey, IP: r.DangerChoice.IP, Device: r.DangerChoice.Device})
}

func (d *RunDefaults) auditDanger(ctx context.Context, id string, from any, to dangerChange) {
	if d.audit == nil {
		return
	}
	who := actor.FromContext(ctx, tenant.Get(ctx)).ID
	if p := actor.Person(ctx); p != "" {
		who = p
	}
	d.audit.Insert(ctx, &auditmodel.Audit{ObjectResource: "runner_danger", ObjectAction: auditmodel.ActionUpdate, ObjectID: id, UserID: who, From: from, To: to})
}
