package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// judgement is one request at the judge. The verdict comes on answer once.
type judgement struct {
	stop   context.CancelFunc
	answer chan verdict
	// left is set when the request goes to the owner, with why.
	left   bool
	reason string
}

// learn notes the model of the agent: a judge must be another one.
func (a *approvalRelay) learn(e *agent.Event) {
	if a.codex {
		a.model = "codex"
		return
	}
	var line struct{ Type, Subtype, Model string }
	if len(e.Raw) > 0 && json.Unmarshal(e.Raw, &line) == nil && line.Type == "system" && line.Subtype == "init" && line.Model != "" {
		a.model = line.Model
	}
}

// startJudge hands a request that no rule matched to the judge, when the hub
// says that one decides for this session. It does not wait: events go on.
func (a *approvalRelay) startJudge(ctx context.Context, p *keeperPool, r *proto.ApprovalReply, v *agent.Approval, run, id string, epoch int64) error {
	if j := a.judged[v.ID]; j != nil {
		// Asked again after a refusal: a verdict counts only with rules that were read.
		if !j.left && (r.Judge == nil || !readable(r.Rules)) {
			j.stop()
			j.left, j.reason = true, "the project's rules could not be read again"
		}
		return nil
	}
	if r.Judge == nil || p.judge == nil || !readable(r.Rules) {
		return nil
	}
	if a.judged == nil {
		a.judged = make(map[string]*judgement)
	}
	key, err := approvalHandle(run, id, epoch, a.sources[v.ID], v)
	if err != nil {
		return err
	}
	jctx, stop := context.WithCancel(ctx)
	// The owner got it before this runner was restarted, and may have answered.
	if i := slices.IndexFunc(r.Pending, func(o proto.SessionApproval) bool { return o.Handle == key }); i >= 0 {
		a.judged[v.ID] = &judgement{stop: stop, left: true, reason: r.Pending[i].Reason}
		return nil
	}
	j := &judgement{stop: stop, answer: make(chan verdict, 1)}
	a.judged[v.ID] = j
	c := &judgeCase{Tool: v.Tool, Input: v.Input, Folder: r.Judge.Folder, TaskTitle: r.Judge.Title, Description: r.Judge.Text, AgentModel: a.model, TaskBranch: r.Judge.Branch, Repos: r.Judge.Repos}
	go func() { j.answer <- p.judge.decide(jctx, c) }()
	return nil
}

// readable: a rule nobody can read may be a deny, so a person decides.
func readable(rules []string) bool {
	return !slices.ContainsFunc(rules, func(line string) bool {
		_, _, err := model.ParseApprovalRule(line)
		return err != nil
	})
}

// leftBy says why the judge left the request to the owner, and whether it is
// still busy with it.
func (a *approvalRelay) leftBy(id string) (reason string, busy bool) {
	j := a.judged[id]
	if j == nil {
		return "", false
	}
	return j.reason, !j.left
}

func (a *approvalRelay) forget(id string) {
	if j := a.judged[id]; j != nil {
		j.stop()
		delete(a.judged, id)
	}
}

func (a *approvalRelay) stopJudging() {
	for id := range a.judged {
		a.forget(id)
	}
}

// applyJudge applies the verdicts that have come. The hub records each one
// first; if it does not, the request goes to the owner.
func (a *approvalRelay) applyJudge(ctx context.Context, p *keeperPool, s agent.Session, run, id string, epoch int64) error {
	pending := s.Pending()
	for i := range pending {
		v := &pending[i]
		j := a.judged[v.ID]
		if j == nil || j.left {
			continue
		}
		var got verdict
		select {
		case got = <-j.answer:
			j.stop()
		default:
			continue
		}
		a.dirty = true
		if got.Decision != model.Allow && got.Decision != model.Deny {
			j.left, j.reason = true, model.JudgeNote(got.Model, got.Reason)
			continue
		}
		key, err := approvalHandle(run, id, epoch, a.sources[v.ID], v)
		if err != nil {
			return err
		}
		call, cancel := context.WithTimeout(ctx, ruleWait)
		_, err = p.hub.SessionApprovals(tryFor(call, 4*time.Second), run, &proto.ApprovalExchange{Op: proto.ApprovalJudge, Session: id, Handle: key, Tool: v.Tool, Decision: got.Decision, Model: got.Model, Reason: got.Reason})
		cancel()
		if _, limited := rateLimited(err); limited {
			j.answer <- got       // it has room: the judge answers once
			delete(a.asked, v.ID) // the rules may have changed until it is sent again
			return err
		}
		if runEnded(err) || errors.Is(err, ErrRevoked) {
			return err
		}
		if err != nil {
			p.log.Warn("the judge's decision is not recorded; a person decides", zap.String("run", run), zap.Error(err))
			j.left, j.reason = true, "its decision could not be recorded"
			continue
		}
		if err = s.Approve(ctx, v.ID, judged(got)); err != nil && !errors.Is(err, agent.ErrUnknownApproval) {
			return fmt.Errorf("apply the judge's decision: %w", err)
		}
	}
	return nil
}

func judged(v verdict) agent.Decision {
	if v.Decision == model.Allow {
		return agent.Decision{Allow: true}
	}
	return agent.Decision{Message: deniedByJudge(v.Reason)}
}

// deniedByJudge tells the agent how to go on.
func deniedByJudge(reason string) string {
	if strings.HasPrefix(reason, runInstead) {
		return "Denied by iamhero's judge: " + reason
	}
	return "Denied by iamhero's judge: " + strings.TrimSuffix(reason, ".") + ". Do not try to reach the same in another way. Go on without it, or ask the owner with ask_owner and owner_hands (kind access) on the task."
}
