package runnercli

import (
	"context"
	"errors"
	"fmt"

	"github.com/i-am-hero-dev/agents/agent"
	"go.uber.org/zap"
)

// oldEvents are the events of a host that a retry replaces, such as the note
// about the loss. The new host's log starts after them.
type oldEvents struct {
	log *agent.EventLog
	pub *KeeperPublisher
}

// sendUnsent sends the events of the old host that the hub has not confirmed.
// With an error f keeps them for the next call.
func (p *keeperPool) sendUnsent(ctx context.Context, f *followed) error {
	old := f.unsent
	if old == nil {
		return nil
	}
	err := retryDeliveryAfter(ctx, p.waits(f.run).retry, func() error {
		events, e := old.log.Since(old.pub.confirmed)
		for i := range events {
			if e = old.pub.send(ctx, &events[i]); e != nil {
				break
			}
		}
		return e
	})
	f.next = max(f.next, old.pub.confirmed+1) // the hub refuses to confirm an older one again
	if errors.Is(err, agent.ErrGap) {         // the log has dropped them: no try can send them
		p.log.Warn("events before a retry are lost", zap.String("run", f.run), zap.Error(err))
		err = nil
	}
	if err != nil {
		return fmt.Errorf("send the events before the retry: %w", err)
	}
	f.unsent = nil
	return nil
}
