package runnercli

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// SessionApprovals is shared by the paired CLI and the live controller.
func (c *Client) SessionApprovals(ctx context.Context, run string, q *proto.ApprovalExchange) (proto.ApprovalReply, error) {
	var out proto.ApprovalReply
	if epoch, ok := proto.LeaseEpoch(ctx); !ok || epoch <= 0 || !runIDRe.MatchString(run) || q.Session == "" {
		return out, ErrStaleEpoch
	}
	err := c.post(ctx, fmt.Sprintf(proto.PathSessionApprovalFmt, url.PathEscape(run)), q, &out)
	return out, err
}

// The keeper source survives reattachment, unlike the host log sequence.
func approvalHandle(run, session string, epoch int64, src *agent.Source, a *agent.Approval) (string, error) {
	raw, err := json.Marshal([]any{run, session, epoch, src, a.ID, a.Tool, a.Input})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

type approvalRelay struct {
	sources map[string]*agent.Source
	dirty   bool
	codex   bool
	// asked are the requests already held against the project's rules.
	asked map[string]bool
	// judged are the requests a judge looks at or has looked at.
	judged map[string]*judgement
	// model is the agent's, as its session said at the start.
	model string
	// after is when the hub takes requests again that a rate limit refused.
	after time.Time
}

func (a *approvalRelay) observe(e *agent.Event) {
	if e.Approval == nil {
		return
	}
	switch e.Kind {
	case agent.EventApproval:
		if e.Source == nil && !a.codex {
			return
		}
		if a.sources == nil {
			a.sources = make(map[string]*agent.Source)
		}
		a.sources[e.Approval.ID] = e.Source
		a.dirty = true
	case agent.EventApprovalDone:
		delete(a.sources, e.Approval.ID)
		delete(a.asked, e.Approval.ID)
		a.forget(e.Approval.ID)
		a.dirty = true
	}
}

// recall observes a request from before a retry when it is still open: only the
// connection to its agent had been lost, and the agent still waits. A request
// of an agent that is gone is not pending in the new session.
func (a *approvalRelay) recall(e *agent.Event, pending []agent.Approval) {
	if e.Kind == agent.EventApproval && e.Approval != nil && slices.ContainsFunc(pending, func(p agent.Approval) bool { return p.ID == e.Approval.ID }) {
		a.observe(e)
	}
}

// sync exchanges open requests and answers with the hub. After a rate limit it waits: the
// refusal decides nothing, so nothing goes to a person because of it.
func (a *approvalRelay) sync(ctx context.Context, p *keeperPool, s agent.Session, run, id string, epoch int64) error {
	if !a.dirty && len(a.sources) == 0 || utc.Now().Before(a.after) {
		return nil
	}
	err := a.exchange(ctx, p, s, run, id, epoch)
	if wait, limited := rateLimited(err); limited {
		a.after = utc.Now().Add(wait)
		p.log.Warn("approvals wait for the hub's rate limit", zap.String("run", run), zap.Duration("for", wait))
		return nil
	}
	return err
}

func (a *approvalRelay) exchange(ctx context.Context, p *keeperPool, s agent.Session, run, id string, epoch int64) error {
	if err := a.applyRules(ctx, p, s, run, id, epoch); err != nil {
		return err
	}
	if err := a.applyJudge(ctx, p, s, run, id, epoch); err != nil {
		return err
	}
	q := proto.ApprovalExchange{Op: proto.ApprovalSync, Session: id}
	pending := s.Pending()
	for i := range pending {
		v := &pending[i]
		src, seen := a.sources[v.ID]
		// A later pending event may already be visible to the host. Wait for
		// its source instead of deleting an answer saved before a restart.
		if !seen {
			return nil
		}
		reason, busy := a.leftBy(v.ID)
		if busy {
			continue // the judge still looks at it
		}
		key, err := approvalHandle(run, id, epoch, src, v)
		if err != nil {
			return err
		}
		q.Pending = append(q.Pending, proto.SessionApproval{Handle: key, Request: v.ID, Tool: v.Tool, Reason: reason})
	}
	call, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	reply, err := p.hub.SessionApprovals(call, run, &q)
	if err != nil {
		if _, limited := rateLimited(err); limited || runEnded(err) || errors.Is(err, ErrRevoked) {
			return err
		}
		p.log.Warn("approval exchange deferred", zap.String("run", run), zap.Error(err))
		return nil
	}
	a.dirty = false
	for _, answer := range reply.Pending {
		if answer.Decision != proto.Allow && answer.Decision != proto.Deny {
			continue
		}
		current := s.Pending()
		for i := range current {
			v := &current[i]
			if _, seen := a.sources[v.ID]; answer.Request != v.ID || !seen {
				continue
			}
			key, e := approvalHandle(run, id, epoch, a.sources[v.ID], v)
			if e != nil {
				return e
			}
			if key != answer.Handle {
				continue
			}
			decision := agent.Decision{Allow: answer.Decision == proto.Allow}
			if !decision.Allow {
				decision.Message = cmp.Or(answer.Message, "Denied by the runner operator")
			}
			if e = s.Approve(ctx, v.ID, decision); e != nil && !errors.Is(e, agent.ErrUnknownApproval) {
				return fmt.Errorf("answer pending request: %w", e)
			}
		}
	}
	return nil
}
