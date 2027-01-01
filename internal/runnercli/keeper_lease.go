package runnercli

import (
	"context"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// lostBeat is how often a lease is renewed while its loss waits for the hub.
const lostBeat = 20 * time.Second

// leaseSilence is how long a lease lives without an answer to its heartbeat.
const leaseSilence = 70 * time.Second

// renewing keeps the lease of ctx until stop is called. The returned context ends with it.
func (c *Client) renewing(ctx context.Context, run string, epoch int64, every time.Duration) (context.Context, func()) {
	lease, cancel := context.WithCancel(beaten(ctx))
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(every)
		defer tick.Stop()
		last := utc.Now()
		for {
			select {
			case <-lease.Done():
				return
			case <-tick.C:
			}
			beat, end := context.WithTimeout(lease, 5*time.Second)
			_, err := c.Readopt(beat, run, epoch)
			end()
			if err == nil {
				last = utc.Now()
			} else if runEnded(err) || utc.Now().Sub(last) >= leaseSilence {
				cancel()
				return
			}
		}
	}()
	return lease, func() { cancel(); <-done }
}

// tellLost reports a lost agent. One the hub refuses for their number goes on beside the
// others, with a heartbeat of its own; told then runs after the hub has it.
func (c *Client) tellLost(ctx context.Context, log *zap.Logger, data, run, id, issue string, every time.Duration, told func()) error {
	epoch, ok := proto.LeaseEpoch(ctx)
	if !ok || epoch <= 0 {
		return ErrStaleEpoch
	}
	t := &tries{first: time.Second}
	l, err := c.newLoss(ctx, data, run, id, issue, t)
	if err != nil {
		return err
	}
	err = l.try(ctx)
	if _, limited := rateLimited(err); !limited {
		l.close()
		if err == nil && told != nil {
			told()
		}
		return err
	}
	c.later.Go(func() {
		lease, stop := c.renewing(ctx, run, epoch, every)
		defer stop()
		err := l.waitOut(lease, err) // one that may be applied, under its number
		unsure := l.loss.unsure
		l.close()
		if _, limited := rateLimited(err); limited && !unsure {
			refused := err // its wait comes first, then the next send
			err = outlastLimit(lease, func() error {
				if e := refused; e != nil {
					refused = nil
					return e
				}
				return c.tellLoss(lease, data, run, id, issue, t)
			})
		}
		if err != nil {
			log.Warn("report a lost agent", zap.String("run", run), zap.Error(err))
		} else if told != nil {
			told()
		}
	})
	return nil
}
