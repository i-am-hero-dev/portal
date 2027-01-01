package runnercli

import (
	"cmp"
	"context"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/keeper"
	"github.com/i-am-hero-dev/agents/providers/claude/claudehost"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

const (
	// attachFor is how long one TakeOver waits for the keeper in all. The
	// runner's start waits for it. A keeper that is well answers at once, but a
	// long session's journal takes a while to read.
	attachFor = 10 * time.Second
	// attachAgainFor is how long, within that, a broken connection is tried again.
	attachAgainFor = 2 * time.Second
)

// patientSession is a Claude session that does not give up at the first broken
// connection to its keeper when a host opens it. That host decides from one
// TakeOver whether the turn is lost, and does not take that back, so the tries
// have to be inside it. Later calls try once: the session may be let go
// meanwhile, and must not be taken back.
//
// A keeper that is well answers the next try. One that was dying is gone a
// moment later, and then the library reads what it wrote down and tells how the
// session ended. Only a journal that broke off while it was read is final, see
// tryOnce.
type patientSession struct {
	*claudehost.Session
	timeout time.Duration
	mu      sync.Mutex
	opened  bool
	err     error // of the first TakeOver, with its tries

	try    sync.Mutex // one try at a time
	unread error      // the journal could not be read to its end; under try
}

// journalUnread is in the library's error when the keeper answered, but its
// journal was not read to the end. That never works while the agent does not
// take a message written to it: the library waits for the outcome.
const journalUnread = "reading the kept process's journal"

func isUnread(err error) bool { return err != nil && strings.Contains(err.Error(), journalUnread) }

// tryOnce is one TakeOver. After a journal that could not be read there is no
// other one: the library gives the next try the same process number, and the
// second end of one process is a panic of the whole runner.
func (s *patientSession) tryOnce(ctx context.Context) (bool, error) {
	s.try.Lock()
	defer s.try.Unlock()
	if s.unread != nil {
		return false, s.unread
	}
	took, err := s.Session.TakeOver(ctx)
	if isUnread(err) {
		s.unread = err
	}
	return took, err
}

// TakeOver implements agent.Keeper.
func (s *patientSession) TakeOver(ctx context.Context) (bool, error) {
	s.mu.Lock()
	first := !s.opened
	s.opened = true
	s.mu.Unlock()
	// The host passes a context without an end, and a keeper that is stuck
	// takes the connection and never answers. A Stop waits for the TakeOver.
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(s.timeout, attachFor))
	defer cancel()
	took, err := s.tryOnce(ctx)
	if !first {
		return took, err
	}
	for end := utc.Now().Add(attachAgainFor); err != nil && !lockTaken(err) && !isUnread(err) && ctx.Err() == nil && utc.Now().Before(end); {
		sleepCtx(ctx, 100*time.Millisecond)
		took, err = s.tryOnce(ctx)
	}
	s.mu.Lock()
	s.err = err
	s.mu.Unlock()
	return took, err
}

// attachIssue is KeeperLost when the host that just opened the session could
// not reach its agent. Nobody would hear that agent, and the library tells of
// the loss only if it knew of a turn, so a person has to retry.
func attachIssue(s agent.Session) string {
	p, ok := s.(*patientSession)
	if !ok {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return model.KeeperLost
	}
	return ""
}

// endUnreached ends the agent of a held session. Most often it is gone. One
// that only could not be reached may run on behind its keeper, and the session
// here has no connection to stop it with.
func (p *keeperPool) endUnreached(ctx context.Context, f *followed) error {
	if p.keepersGone(ctx, f.run) {
		return nil
	}
	row, err := p.record(f.id)
	if err != nil {
		return err
	}
	return p.endAgent(ctx, f.run, f.id, row.Spec.Options["backend"] == SandboxDocker)
}

// keepersGone asks the sockets of the run's keepers. After a reboot the pid
// that a keeper wrote down may belong to another program.
func (p *keeperPool) keepersGone(ctx context.Context, run string) bool {
	dirs, err := filepath.Glob(filepath.Join(keeperBase(p.data, run), "[0-9]*"))
	if err != nil {
		return false
	}
	for _, dir := range dirs {
		call, cancel := context.WithTimeout(ctx, min(time.Second, p.waits(run).signal))
		conn, err := keeper.Attach(call, dir, math.MaxInt64) // past the end: takes nothing over
		cancel()
		if err == nil {
			_ = conn.Close()
		}
		if !errors.Is(err, syscall.ECONNREFUSED) && !errors.Is(err, syscall.ENOENT) {
			return false
		}
	}
	return true
}
