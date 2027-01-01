package runnercli

import (
	"context"

	"github.com/i-am-hero-dev/agents/agent"
)

// nextTurn reports whether the session works on after the turn that ev ended: a Claude
// session on a goal that changed meanwhile, a review of a commit on its next pass. why
// says that it should have, and could not.
func (p *keeperPool) nextTurn(ctx context.Context, f *followed, s agent.Session, pub *KeeperPublisher, ev *agent.Event) (more bool, why string, err error) {
	if cod, is := s.(*hostedCodex); is {
		if cod.passes == nil || f.isStopping() || f.endedAtLimit(ev) { // no reset to wait for: it would only fail again
			return false, "", nil
		}
		cod.passes.Counted = pub.counted
		if thread, e := codexThread(cod); e != nil {
			cod.passes.Turns++
			p.warnPasses(f.run, e)
		} else {
			cod.passes.Turns = thread.Turns
		}
		more, why = p.nextPass(ctx, f, s, cod.passes, cod.passes.after(ev.Turn, pub.turnUSD))
		return more, why, nil
	}
	ok := ev.Turn != nil && !ev.Turn.IsError
	err = retryDelivery(ctx, func() (e error) {
		more, e = p.settleTurn(ctx, f.run, f.id, ok && !f.isStopping())
		return e
	})
	if err != nil && !runEnded(err) {
		return false, "", err
	}
	return more, "", nil
}
