package runnercli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/permissions"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// ruleDecision returns the first project rule that matches the request. The
// rules are applied here and not on the hub, because only the runner has the
// real input; the hub stores a redacted copy. ok is false when no rule matches.
func ruleDecision(ctx context.Context, rules []string, v *agent.Approval) (rule string, allow, ok bool) {
	if v.Tool == model.QuestionTool {
		return "", false, false
	}
	for _, line := range rules {
		decision, pattern, err := model.ParseApprovalRule(line)
		if err != nil {
			// A rule nobody can read may be a deny: what comes after it does
			// not count, a person decides.
			return "", false, false
		}
		r := permissions.Allow(pattern)
		if decision == model.Deny {
			r = permissions.Deny(model.WholeServer(pattern), "")
		}
		one := permissions.Policy{Rules: []permissions.Rule{r}}
		// One rule at a time: the policy's own default is a deny, while an
		// unmatched request here goes to a person.
		if d := one.Decide(ctx, permissions.Request{Tool: v.Tool, Input: v.Input}); d.Effect != permissions.EffectDefaultDeny {
			if d.Allowed() && model.NeedsPerson(v.Tool, v.Input) {
				return "", false, false
			}
			return line, d.Allowed(), true
		}
	}
	return "", false, false
}

// ruleWait bounds a call of the rules with its wait for a rate limit.
const ruleWait = 8 * time.Second

// applyRules settles routine requests before a person hears of them. The hub
// records each decision first; if it does not, the request goes to a person.
func (a *approvalRelay) applyRules(ctx context.Context, p *keeperPool, s agent.Session, run, id string, epoch int64) error {
	var fresh []agent.Approval
	for _, v := range s.Pending() {
		if _, seen := a.sources[v.ID]; seen && !a.asked[v.ID] {
			fresh = append(fresh, v)
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	if a.asked == nil {
		a.asked = make(map[string]bool)
	}
	// The follow loop stands here: it waits for a short rate limit, a long one refuses.
	read, cancel := context.WithTimeout(ctx, ruleWait)
	defer cancel()
	call := tryFor(read, 4*time.Second)
	reply, err := p.hub.SessionApprovals(call, run, &proto.ApprovalExchange{Op: proto.ApprovalRules, Session: id})
	if _, limited := rateLimited(err); limited || runEnded(err) || errors.Is(err, ErrRevoked) {
		return err
	}
	if err != nil {
		p.log.Warn("approval rules unavailable; a person decides", zap.String("run", run), zap.Error(err))
	}
	for i := range fresh {
		v := &fresh[i]
		a.asked[v.ID] = true
		rule, allow, ok := ruleDecision(ctx, reply.Rules, v)
		if ok {
			a.forget(v.ID) // a rule of now stands above a verdict that waits
		} else {
			if err = a.startJudge(ctx, p, &reply, v, run, id, epoch); err != nil {
				return err
			}
			continue
		}
		key, err := approvalHandle(run, id, epoch, a.sources[v.ID], v)
		if err != nil {
			return err
		}
		q := proto.ApprovalExchange{Op: proto.ApprovalSettle, Session: id, Handle: key, Tool: v.Tool, Rule: rule, Decision: proto.Deny}
		if allow {
			q.Decision = proto.Allow
		}
		settle, end := context.WithTimeout(ctx, ruleWait)
		_, err = p.hub.SessionApprovals(tryFor(settle, 4*time.Second), run, &q)
		end()
		if err != nil {
			if _, limited := rateLimited(err); limited {
				delete(a.asked, v.ID) // the rules are asked for it again
				return err
			}
			if runEnded(err) || errors.Is(err, ErrRevoked) {
				return err
			}
			p.log.Warn("rule decision not recorded; a person decides", zap.String("run", run), zap.Error(err))
			continue
		}
		d := agent.Decision{Allow: allow}
		if !allow {
			d.Message = "Denied by a project rule"
		}
		if err = s.Approve(ctx, v.ID, d); err != nil && !errors.Is(err, agent.ErrUnknownApproval) {
			return fmt.Errorf("apply approval rule: %w", err)
		}
	}
	return nil
}
