package runnercli

import (
	"context"

	"github.com/i-am-hero-dev/agents/agent"
)

// spoolMost is how many bytes of events wait in the runner before it stops reading.
const spoolMost = 64 << 20

// spool reads the stream also while the hub takes nothing: the host's log keeps a limited
// number and closes a reader that falls behind. It commits nothing.
func spool(ctx context.Context, in <-chan agent.Event, most int) <-chan agent.Event {
	out := make(chan agent.Event)
	go func() {
		defer close(out)
		var waiting []agent.Event
		held := 0
		for in != nil || len(waiting) > 0 {
			from, to, next := in, chan<- agent.Event(nil), agent.Event{}
			if held >= most {
				from = nil
			}
			if len(waiting) > 0 {
				to, next = out, waiting[0]
			}
			select {
			case <-ctx.Done():
				return
			case e, ok := <-from:
				if !ok {
					in = nil
					continue
				}
				waiting, held = append(waiting, e), held+weight(&e)
			case to <- next:
				held -= weight(&next)
				waiting[0] = agent.Event{}
				waiting = waiting[1:]
			}
		}
	}()
	return out
}

// weight is about what an event takes of the memory: its texts are most of it.
func weight(e *agent.Event) int {
	n := 64 + len(e.Text) + len(e.Err) + len(e.Raw)
	if e.Tool != nil {
		n += len(e.Tool.Input) + len(e.Tool.Output)
	}
	return n
}
