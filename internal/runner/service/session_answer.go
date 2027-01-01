package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"go.mongodb.org/mongo-driver/v2/bson"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// WebAnswer is a person's click on an approval card. Epoch and Handle are the
// ones the card was drawn with, so an old card cannot answer a new request.
type WebAnswer struct {
	Run, Handle, Decision string
	Epoch                 int64
	IP, Device            string
}

// ApprovalCard is one open request as the session page shows it.
type ApprovalCard struct {
	model.SessionApproval
	// Description and Input come from the stored, redacted event.
	Description, Input string
	// Complete: the whole input can be shown, so it can be allowed.
	Complete bool
	// AnswerBy is when it is refused without an answer, zero = never.
	AnswerBy time.Time
}

// AnswerOnWeb checks the caller again at the moment of the decision: the page
// may have been opened before a membership, a lease or the request changed.
func (s SessionApprovals) AnswerOnWeb(ctx context.Context, a WebAnswer) error {
	// Only a browser session has a person. An API token, which the agent
	// itself may hold, must never approve the agent's own request.
	person := actor.Person(ctx)
	if person == "" || areascope.From(ctx) != nil {
		return errx.Forbidden("only a signed-in member without an area limit can answer approvals")
	}
	oid, err := bson.ObjectIDFromHex(a.Run)
	if err != nil {
		return runner.ErrRunNotFound
	}
	if !validHandle(a.Handle) || (a.Decision != model.Allow && a.Decision != model.Deny) {
		return errx.Validation("choose allow or deny")
	}
	r, err := s.Runs.Get(ctx, tenant.MustGet(ctx), oid)
	if err != nil {
		return err
	}
	if _, err = s.Tasks.GetByID(ctx, r.TaskID.Hex()); err != nil {
		return err
	}
	if err = requireRunOwner(ctx, r); err != nil {
		return err
	}
	ctx = proto.WithLeaseEpoch(ctx, a.Epoch)
	if a.Epoch <= 0 || runner.CheckLease(ctx, r) != nil {
		return errx.Conflict("This card is out of date: the runner's lease changed. Nothing was sent.")
	}
	if a.Decision == model.Allow {
		if err = s.allowable(ctx, r, a.Handle); err != nil {
			return err
		}
	}
	return s.answer(ctx, r, &model.ApprovalRecord{Handle: a.Handle, Decision: a.Decision, Via: model.ApprovedOnWeb, ActorID: person, IP: a.IP, Device: a.Device})
}

// allowable refuses a yes to something the page could not show in full. A
// request that is already settled passes: answer explains what happened.
func (s SessionApprovals) allowable(ctx context.Context, r *model.Run, handle string) error {
	cards, err := s.Cards(ctx, r)
	if err != nil {
		return err
	}
	for i := range cards {
		if c := &cards[i]; c.Handle == handle && c.Decision == "" {
			if c.Tool == model.QuestionTool {
				return errx.Conflict("A question needs a written answer; it cannot just be allowed.")
			}
			if !c.Complete {
				return errx.Conflict("The full request is not stored here, so it cannot be allowed from the web.")
			}
		}
	}
	return nil
}

// answer lets exactly one decision through and tells the others who was first.
func (s SessionApprovals) answer(ctx context.Context, r *model.Run, rec *model.ApprovalRecord) error {
	for _, p := range r.PendingApprovals() {
		if p.Handle == rec.Handle {
			rec.Tool = p.Tool
		}
	}
	rec.At = utc.Now()
	if err := s.refuseUnanswered(ctx, r, rec.At); err != nil {
		return err
	}
	won, err := s.Store.Answer(ctx, r, rec)
	if err != nil {
		return err
	}
	if won {
		s.recorded(ctx, r, rec)
		return nil
	}
	fresh, err := s.Runs.Get(ctx, r.TenantID, r.ID)
	if err != nil {
		return err
	}
	if old := fresh.SettledApproval(rec.Handle); old != nil && old.Via == model.RefusedUnanswered {
		return errx.Conflict("Too late: nobody answered in time, so this request was denied at " + old.At.UTC().Format("02 Jan 15:04:05 UTC") + ".")
	} else if old != nil {
		return errx.Conflict(fmt.Sprintf("This request was already answered: %s, %s.", old.Decision, old.At.UTC().Format("02 Jan 15:04:05 UTC")))
	}
	// Its line may be gone from the log; who decided is on the request.
	if slices.ContainsFunc(fresh.PendingApprovals(), func(p model.SessionApproval) bool {
		return p.Handle == rec.Handle && p.Via == model.RefusedUnanswered
	}) {
		return errx.Conflict("Too late: nobody answered in time, so this request was denied.")
	}
	if fresh.OutOfReach() {
		return errx.Conflict("The connection to the agent is lost. Nothing was sent. Press Retry first.")
	}
	return errx.Conflict("This request is no longer waiting for an answer. Nothing was sent.")
}

// settleByRule records what a rule decided. The rule must still be in force:
// the owner may have removed it since the runner read the list.
func (s SessionApprovals) settleByRule(ctx context.Context, r *model.Run, q *proto.ApprovalExchange) error {
	project, err := s.projectRules(ctx, r)
	if err != nil {
		return err
	}
	decision, _, err := model.ParseApprovalRule(q.Rule)
	if err != nil || decision != q.Decision || q.Tool == model.QuestionTool || !slices.Contains(r.RulesWith(project), q.Rule) {
		return errx.Conflict("no such approval rule")
	}
	via := model.ApprovedByRule
	if !slices.Contains(project, q.Rule) {
		if !model.IsOwnToolRule(q.Rule, q.Tool) {
			return errx.Conflict("this approval rule is for another tool")
		}
		via = model.ApprovedOwnTools
	}
	rec := &model.ApprovalRecord{Handle: q.Handle, Tool: q.Tool, Decision: q.Decision, Rule: q.Rule, Via: via, ActorID: r.RunnerID.Hex(), At: utc.Now()}
	won, err := s.Store.Settle(ctx, r, rec)
	if err != nil {
		return err
	}
	if won {
		s.recorded(ctx, r, rec)
		return nil
	}
	fresh, err := s.Runs.Get(ctx, r.TenantID, r.ID)
	if err != nil {
		return err
	}
	// A lost reply is repeated with the same handle: the same answer again.
	if old := fresh.SettledApproval(q.Handle); old != nil && (old.Via == model.ApprovedByRule || old.Via == model.ApprovedOwnTools) && old.Decision == q.Decision {
		return nil
	}
	return errx.Conflict("request already with a person")
}

func (s SessionApprovals) projectRules(ctx context.Context, r *model.Run) ([]string, error) {
	if s.Rules == nil {
		return nil, nil
	}
	// The rules of whose machine it runs on, never another member's.
	d, err := s.Rules.ForTask(actor.WithOwner(ctx, r.Owner()), r.TaskID.Hex())
	if err != nil || d == nil {
		return nil, err
	}
	return d.ApprovalRules, nil
}

func (s SessionApprovals) recorded(ctx context.Context, r *model.Run, rec *model.ApprovalRecord) {
	if s.Audit != nil {
		s.Audit.Insert(tenant.Set(ctx, r.TenantID), &auditmodel.Audit{
			ObjectResource: "session_approval", ObjectAction: auditmodel.ActionUpdate, ObjectID: r.ID.Hex(), UserID: rec.ActorID, To: rec,
		})
	}
	s.changed(r)
}

// Cards joins the open requests with their stored events.
func (s SessionApprovals) Cards(ctx context.Context, r *model.Run) ([]ApprovalCard, error) {
	pending := r.PendingApprovals()
	if len(pending) == 0 || !model.IsLive(r.State) {
		return nil, nil
	}
	ids := make([]string, len(pending))
	for i := range pending {
		ids[i] = requestHash(pending[i].Request)
	}
	events, err := s.Store.ApprovalEvents(ctx, r, ids)
	if err != nil {
		return nil, err
	}
	out := make([]ApprovalCard, len(pending))
	for i := range pending {
		out[i].SessionApproval, out[i].AnswerBy = pending[i], r.AnswerBy(&pending[i])
		showRequest(&out[i], events[ids[i]])
	}
	return out, nil
}

// showRequest fills a card from the stored events of its request id. An agent
// that used one id for two different calls gets no Allow: the page could show
// one of them while the runner is waiting on the other.
func showRequest(c *ApprovalCard, rows []model.SessionEvent) {
	for i := range rows {
		var e agent.Event
		if rows[i].Truncated || json.Unmarshal([]byte(rows[i].Payload), &e) != nil || e.Approval == nil || e.Approval.Tool != c.Tool {
			c.Complete = false
			return
		}
		input := string(e.Approval.Input)
		if c.Complete && c.Input != input {
			c.Complete = false
			return
		}
		c.Description, c.Input, c.Complete = e.Approval.Description, input, true
	}
}

// requestHash is the request id as stored with events.
func requestHash(id string) string { return model.RequestHash(id) }
