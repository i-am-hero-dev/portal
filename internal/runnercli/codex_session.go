package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/providers/codex"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// hostedCodex implements the host's detach lifecycle using a subscription.
// There is no keeper journal. Sequence numbers belong to the host log.
type hostedCodex struct {
	*codex.Session
	threadFile string
	sessions   string        // where Codex keeps the files of its threads
	passes     *reviewPasses // nil = it reviews no commit
}

func (s *hostedCodex) Capabilities() agent.Capabilities {
	c := s.Session.Capabilities()
	c.Keep = true
	return c
}
func (s *hostedCodex) Detach(context.Context) error { s.Session.Detach(); return nil }
func (s *hostedCodex) TakeOver(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if s.ThreadID() == "" {
		return false, errors.New("no saved Codex thread")
	}
	if err := s.Attach(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func openCodex(data string, spec *host.Spec, servers map[string]codex.MCPServer) (*hostedCodex, error) {
	path, err := codexSocket(data, spec.Options["daemon"])
	if err != nil {
		return nil, err
	}
	file := filepath.Join(keeperBase(data, spec.Options["runID"]), "thread")
	var thread string
	if _, statErr := os.Lstat(file); spec.Existing || statErr == nil {
		raw, e := os.ReadFile(file)
		if e != nil || len(raw) == 0 {
			return nil, errors.New("missing Codex thread")
		}
		thread = string(raw)
	}
	s, err := codex.Open(codex.Config{ID: spec.ID, Socket: path, Cwd: spec.WorkDir, ThreadID: thread, ApprovalPolicy: "on-request", Sandbox: "read-only", MCPServers: servers})
	if err != nil {
		return nil, err
	}
	passes, err := loadPasses(passesFile(data, spec.Options["runID"]))
	if err != nil {
		return nil, err
	}
	return &hostedCodex{passes: passes, Session: s, threadFile: file, sessions: filepath.Join(data, "codex", "home", "sessions")}, nil
}

func (l *Loop) createCodex(ctx context.Context, r *proto.Run) error {
	p := l.keepers
	if !l.Cfg.CodexSessions || p == nil || p.host == nil || r.LeaseEpoch <= 0 || !runIDRe.MatchString(r.ID) {
		return errors.New("hosted Codex unavailable")
	}
	instance, err := ensureCodex(ctx, p.data)
	if err != nil {
		return notFilled(err)
	}
	retireDaemons(ctx, p.data, p.log, stopCodexDaemon)
	if len(r.ReviewTasks) > 0 {
		servers, serr := l.reviewServer(r)
		if serr != nil {
			return serr
		}
		p.hub.threadServers.Store(r.ID, servers)
		defer p.hub.threadServers.Delete(r.ID)
	}
	return l.startTwice(ctx, r, func() error {
		own := *r // a failed start removed the folder: each try fills a new one
		folders, err := l.workspace().Prepare(ctx, own.ID, own.TaskKey, nil)
		if err != nil {
			return notFilled(err)
		}
		if len(own.ReviewTasks) > 0 {
			if err = l.fillReview(ctx, &own, folders.Scratch); err != nil {
				return err
			}
		}
		if err = os.MkdirAll(keeperBase(p.data, own.ID), 0o700); err != nil {
			return errors.Join(notFilled(fmt.Errorf("folder of the session: %w", err)), os.RemoveAll(folders.Scratch))
		}
		spec := KeeperSpec(&own, newUUID())
		spec.WorkDir = folders.Scratch
		spec.Options["pipeline"] = model.CodexPipeline
		spec.Options["daemon"] = instance
		return l.startPrepared(ctx, &own, &spec, nil)
	})
}

// Save the thread before starting inference. A crash cannot cause the
// initial task to be submitted twice.
func (s *hostedCodex) prepare(ctx context.Context, checkGoal bool) error {
	if err := s.Attach(ctx); err != nil {
		return err
	}
	if err := os.WriteFile(s.threadFile, []byte(s.ThreadID()), 0o600); err != nil {
		return err
	}
	if checkGoal {
		s.Log().Append(agent.Event{Kind: "goal", Err: "unsupported"})
	}
	return nil
}

// ready reports whether the session can be followed after a restart of the runner.
func (s *hostedCodex) ready() bool {
	switch s.State() {
	case agent.StateLive:
		if h, err := readLimit(filepath.Dir(s.threadFile)); err == nil && h.waiting() {
			return true // it waits for the reset of its usage limit
		}
		s.endedTurn()
		return true
	case agent.StateBusy:
		return true
	default:
		return false
	}
}
