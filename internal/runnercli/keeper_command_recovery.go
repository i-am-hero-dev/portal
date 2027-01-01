package runnercli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"go.uber.org/zap"
	"iamhero.dev/internal/runner/proto"
)

// Keep the minimum fence outside the host registry. Even a broken record
// must not force a restart to guess the current lease or resend a prompt.
type commandLease struct {
	Session string
	Epoch   int64
}

const commandLeaseFile = "command-lease.json"

func saveCommandLease(data, run, id string, epoch int64) error {
	dir := keeperBase(data, run)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	b, err := json.Marshal(commandLease{id, epoch})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".lease-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, commandLeaseFile))
}

func (c *Client) closeOrphanCommands(ctx context.Context, data string, eligible map[string]bool, log *zap.Logger) {
	if data == "" {
		return
	}
	dirs, err := os.ReadDir(filepath.Join(data, "keepers"))
	if err != nil {
		if !os.IsNotExist(err) {
			log.Warn("read command leases", zap.Error(err))
		}
		return
	}
	for _, d := range dirs {
		run := d.Name()
		if !d.IsDir() || !runIDRe.MatchString(run) || eligible[run] {
			continue
		}
		b, e := os.ReadFile(filepath.Join(keeperBase(data, run), commandLeaseFile))
		if os.IsNotExist(e) {
			continue
		}
		var lease commandLease
		if e != nil || json.Unmarshal(b, &lease) != nil || lease.Session == "" || lease.Epoch <= 0 {
			log.Warn("invalid command lease", zap.String("run", run))
			continue
		}
		c.closeLostCommands(ctx, run, lease.Session, lease.Epoch, 0, log, nil)
	}
}

// closeLostCommands closes the commands of a session that has no agent, then runs then. A
// rate limit does not hold up the start: it is waited out beside it, under a heartbeat of
// its own when then reports the session, and then still runs after the close.
func (c *Client) closeLostCommands(ctx context.Context, run, id string, epoch int64, every time.Duration, log *zap.Logger, then func()) {
	ctx = proto.WithLeaseEpoch(ctx, epoch)
	p := keeperPool{hub: c, log: log}
	once := func(ctx context.Context) error {
		_, e := p.commandExchange(tryFor(ctx, 5*time.Second), run, id, &proto.CommandRequest{Op: proto.CommandClose})
		return e
	}
	done := func(err error) {
		if err != nil && !runEnded(err) {
			log.Warn("seal commands", zap.String("run", run), zap.Error(err))
		}
		if then != nil {
			then()
		}
	}
	noWait := make(chan struct{})
	close(noWait)
	err := once(untilStop(ctx, noWait))
	if _, limited := rateLimited(err); !limited {
		done(err)
		return
	}
	// Nothing tries this again in this process.
	c.later.Go(func() {
		lease, stop := ctx, func() {}
		if then != nil {
			lease, stop = c.renewing(ctx, run, epoch, every)
		}
		defer stop()
		done(outlastLimit(lease, func() error { return once(lease) }))
	})
}
