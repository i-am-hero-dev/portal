package runnercli

import (
	"context"
	"github.com/i-am-hero-dev/agents/agent"
	"go.uber.org/zap"
	"iamhero.dev/pkg/utc"
	"time"
)

func (c *Client) keepGrant(ctx context.Context, k agent.Keeper, data, run string, epoch int64, log *zap.Logger) {
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	last := utc.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if running, e := inspectKeeper(data, run); !running || e != nil {
			if e != nil {
				log.Warn("check keeper", zap.Error(e))
			}
			return
		}
		live, err := inspectKeeperForGrant(ctx, c, run, epoch)
		if ctx.Err() != nil {
			return
		}
		if live {
			last = utc.Now()
			continue
		}
		if err != nil && !runEnded(err) && utc.Now().Sub(last) < 70*time.Second {
			continue
		}
		log.Warn("keeper grant lost", zap.String("run", run), zap.Error(err))
		end, cancel := context.WithTimeout(ctx, 5*time.Second)
		if e := k.Detach(end); e != nil {
			log.Warn("detach keeper", zap.String("run", run), zap.Error(e))
		}
		cancel()
		return
	}
}

func inspectKeeperForGrant(ctx context.Context, c *Client, run string, epoch int64) (bool, error) {
	beat, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	r, err := c.Readopt(beat, run, epoch)
	return err == nil && !r.Cancel && (r.State == "preparing" || r.State == "running" || r.State == "waiting"), err
}
