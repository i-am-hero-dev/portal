package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/logctx"
)

// The orchestrator is one session that stays. What woke it comes as a message,
// and its turn on that message is a tick. A new session takes over when the live
// one died, was stopped or is outdated; it goes on from the state the last tick left.

const (
	// openLook is how often a project that is off or paused is looked at while its session
	// ends.
	openLook = 5 * time.Minute
	// turnLook is the same while a turn goes on, so that one that hangs is found within a
	// minute: the workflow adds the 10 seconds of Gather, whatever the heartbeat is.
	turnLook = 45 * time.Second
)

// maxState bounds what one tick leaves for the next, in characters. The rules name it.
const maxState = 1500

// rulesID names the rules of this version of iamhero: a live session keeps the ones
// it was started with.
var rulesID = func() string {
	sum := sha256.Sum256([]byte(rules))
	return hex.EncodeToString(sum[:8])
}()

// sessions leaves out the ticks that have no run of their own: their cost is that
// of the session.
func sessions(runs []model.Run) []model.Run {
	return slices.DeleteFunc(slices.Clone(runs), func(r model.Run) bool { return !r.Session.IsZero() }) //nolint:gocritic // read once
}

// tickOf is the run on the card that the session works on.
func tickOf(runs []model.Run, l *orchestrator.LiveRun, session *model.Run) *model.Run {
	if l.Tick != nil {
		if i := slices.IndexFunc(runs, func(r model.Run) bool { return r.RunID == l.Tick.ID }); i >= 0 { //nolint:gocritic // read once
			return &runs[i]
		}
	}
	return session
}

// startTick gives the waiting session its next message, or ends a session that is
// outdated: its end wakes the project, and a new one gets the same events.
func (s *Service) startTick(ctx context.Context, st *orchestrator.State, run *model.Run, text string) (*model.Run, error) {
	session := st.Session.RunID
	if why := s.outdated(st); why != "" {
		logctx.L(ctx, s.cfg.Logger).Info("a new orchestrator session takes over", zap.String("project_id", run.ProjectID.Hex()), zap.String("run", session.Hex()), zap.String("why", why))
		switch err := s.cfg.Own.FinishSession(ctx, session, why); {
		case err == nil:
			s.noteReplaced(ctx, session, why)
		case !errors.Is(err, runner.ErrNotIdle):
			return nil, err
		}
		return nil, fmt.Errorf("%w: %s, a new session takes over", orchestrator.ErrRunning, why)
	}
	s.watch(ctx, st.Session)
	run.Session, run.From, run.FromUSD = session, st.Live.High, st.Live.USD
	err := s.record(ctx, run, func() error { return s.cfg.Own.StartTick(ctx, session, run.RunID, text) })
	if errors.Is(err, runner.ErrNotIdle) {
		return nil, orchestrator.ErrRunning
	}
	if err != nil {
		return nil, err
	}
	s.changed(ctx, run.ProjectID)
	return run, nil
}

// noteReplaced: the next look copies the reason from the run, so a failure here is only logged.
func (s *Service) noteReplaced(ctx context.Context, session bson.ObjectID, why string) {
	if err := s.cfg.Store.SetReplaced(ctx, session, why); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: why the session was replaced is not stored", zap.String("run", session.Hex()), zap.Error(err))
	}
}

// outdated says why the live session cannot go on, "" when it can.
func (s *Service) outdated(st *orchestrator.State) string {
	switch {
	case st.Session.Rules != rulesID:
		return "the rules of the orchestrator changed"
	case st.Live.OwnerID != st.Settings.OwnerID:
		return "it runs for another member than the settings say"
	case s.now().Sub(st.Session.At) >= runnermodel.OrchestratorSession:
		return "it is a day old"
	}
	return ""
}

// letGo ends the session of an orchestrator that is off or paused, after its tick.
func (s *Service) letGo(ctx context.Context, st *orchestrator.State, now time.Time) (Next, error) {
	if st.Session == nil || st.Live.Tick == nil { // a run without ticks ends by itself
		return Next{Over: true}, nil
	}
	if st.Live.Idle {
		if err := s.cfg.Own.FinishSession(ctx, st.Session.RunID, ""); err != nil && !errors.Is(err, runner.ErrNotIdle) {
			return Next{}, err
		}
		return Next{At: now.Add(openLook)}, nil
	}
	return s.watchTurn(ctx, st.Session, now), nil
}

// noteTick stores why the session was asked to end, and the end of its last tick, once.
func (s *Service) noteTick(ctx context.Context, projectID, session bson.ObjectID, l *orchestrator.LiveRun) error {
	if l != nil && l.FinishWhy != "" {
		if err := s.cfg.Store.SetReplaced(ctx, session, l.FinishWhy); err != nil {
			return err
		}
	}
	if l == nil || l.Tick == nil || l.Tick.EndedAt == nil {
		return nil
	}
	r := &model.Run{RunID: l.Tick.ID, EndedAt: *l.Tick.EndedAt}
	r.To, r.State, r.USD = l.Tick.To, stateOf(l.Tick.Answer), l.USD
	if r.RunID != session {
		from, err := s.cfg.Store.TickCost(ctx, r.RunID)
		if err != nil {
			return err
		}
		r.USD = max(0, l.USD-from)
	}
	news, err := s.cfg.Store.EndTick(ctx, r)
	if err != nil || !news {
		return err
	}
	s.changed(ctx, projectID)
	if err = s.ReadLogs(ctx); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: a log is read again in a minute", zap.Error(err))
	}
	return nil
}

// lastTick stores the end of the last tick of a run that is over: it may have
// ended well a moment before.
func (s *Service) lastTick(ctx context.Context, projectID, runID bson.ObjectID) error {
	l, err := s.cfg.Facts.Live(ctx, runID)
	if errors.Is(err, orchestrator.ErrNoRun) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.noteTick(ctx, projectID, runID, l)
}

// stateOf is what stands between the last <state> and </state> of an answer.
func stateOf(answer string) string {
	end := strings.LastIndex(answer, "</state>")
	if end < 0 {
		return ""
	}
	start := strings.LastIndex(answer[:end], "<state>")
	if start < 0 {
		return ""
	}
	state := []rune(strings.ToValidUTF8(strings.TrimSpace(answer[start+len("<state>"):end]), ""))
	return string(state[:min(len(state), maxState)])
}
