package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Messenger queues a message for a session. The agent inbox service refuses
// a session that ended or has no live channel (a dead-session error), which
// is not the same as "sent, outcome unknown".
type Messenger interface {
	SendToSession(ctx context.Context, sessionID, text, by string) (*agentmsg.Message, error)
}

// TaskHolds finds a task by key and drops its claim; the task service.
type TaskHolds interface {
	GetByKey(ctx context.Context, key string) (*taskmodel.Task, error)
	ReleaseHeldBy(ctx context.Context, taskID, holderID string) (*taskmodel.Task, error)
}

// StuckActions are what the owner can do about a session estimated stuck.
// Every action first checks, against the stored session, that it still holds
// the task the owner was looking at: the page may be a minute old, and a
// session that moved on or released the task must not be nudged or have the
// task taken from under its new work.
type StuckActions struct {
	Store agentevent.RecentSessionStorage
	Msgs  Messenger
	Tasks TaskHolds
	// Machines tells whether the session's machine looks gone (nil: not checked).
	Machines agentevent.MachineReader
}

// holder loads the session and checks it still holds taskKey.
func (a *StuckActions) holder(ctx context.Context, sessionID, taskKey string) (*model.Session, error) {
	s, err := a.Store.FindSession(ctx, sessionID)
	if errors.Is(err, agentevent.ErrSessionNotFound) {
		return nil, errx.NotFound("session not found")
	}
	if err != nil {
		return nil, fmt.Errorf("load session: %w", err)
	}
	if s.Closed {
		return nil, errx.Conflict(fmt.Sprintf("session %s has ended, so it no longer holds %s", sessionID, taskKey))
	}
	if !s.Bound() || s.TaskKey != taskKey || taskKey == "" {
		return nil, errx.Conflict(fmt.Sprintf("session %s no longer holds %s; nothing was done", sessionID, taskKey))
	}
	return s, nil
}

// claimed loads the task and checks that its active claim belongs to this
// session. The session row only says what the session was last bound to; the
// task's claim is what says who holds it now, so a stale row (claim expired,
// another session took over) is refused here.
func (a *StuckActions) claimed(ctx context.Context, s *model.Session, taskKey string) (*taskmodel.Task, error) {
	t, err := a.Tasks.GetByKey(ctx, strings.TrimSpace(taskKey))
	if err != nil {
		return nil, err
	}
	if t.ID != *s.TaskID || !t.Claim.ActiveAt(utc.Now()) || !s.Holds(t.Claim.ActorID) {
		return nil, errx.Conflict(fmt.Sprintf("session %s does not hold the claim on %s now; nothing was done", s.SessionID, taskKey))
	}
	return t, nil
}

// Nudge sends the session a message through the relay. A session that
// ended or has no live channel is refused by the inbox with its
// dead-session error, passed on as it is.
func (a *StuckActions) Nudge(ctx context.Context, sessionID, taskKey string) error {
	s, err := a.holder(ctx, sessionID, taskKey)
	if err != nil {
		return err
	}
	t, err := a.claimed(ctx, s, taskKey)
	if err != nil {
		return err
	}
	if err = a.stillStuck(ctx, s, t); err != nil {
		return err
	}
	silentMinutes := int(utc.Now().Sub(s.LastEventAt).Minutes())
	text := fmt.Sprintf("Nudge from the owner: no hook event from you for about %d min while you hold %s. "+
		"If you are still working, carry on. If you are blocked, say so with comment_task or ask_owner. "+
		"If you stopped, release_task.", silentMinutes, taskKey)
	if _, err := a.Msgs.SendToSession(ctx, sessionID, text, ""); err != nil {
		return err
	}
	return nil
}

// stillStuck refuses a nudge when the session no longer fits the stuck
// estimate it was offered under: it has an open question to the owner (it is
// waiting for the answer, not stalled) or its machine looks gone (a message
// would go nowhere). Read now, not from the page the owner clicked on.
func (a *StuckActions) stillStuck(ctx context.Context, s *model.Session, t *taskmodel.Task) error {
	now := utc.Now()
	if h := taskmodel.NewHold(t, now); h.Asks(s.SessionID, s.Holds(h.ClaimActor)) {
		return errx.Conflict(fmt.Sprintf("session %s is waiting for your answer to a question on %s, so it is not stuck; nothing was sent", s.SessionID, t.Key))
	}
	if a.Machines == nil {
		return nil
	}
	seen, err := a.Machines.RunnersSeen(ctx)
	if err != nil {
		// Runner data is an extra check: a failed read must not block a nudge,
		// but it is not silent either.
		return fmt.Errorf("read runners before the nudge: %w", err)
	}
	if model.MachineGone(seen[machineKey(s)], s.LastEventAt, now) {
		return errx.Conflict(fmt.Sprintf("the machine of session %s looks gone (its runner has not called in for %d min); nothing was sent", s.SessionID, int(model.MachineGoneAfter.Minutes())))
	}
	return nil
}

// ReleaseTask drops the task's claim and unbinds the session. It does not
// need the session to be reachable: freeing a task from a dead session is
// what it is for. The claim is cleared only if this session still holds it,
// conditioned in the same write, so a newer holder keeps its lease.
func (a *StuckActions) ReleaseTask(ctx context.Context, sessionID, taskKey string) error {
	s, err := a.holder(ctx, sessionID, taskKey)
	if err != nil {
		return err
	}
	t, err := a.claimed(ctx, s, taskKey)
	if err != nil {
		return err
	}
	if _, err := a.Tasks.ReleaseHeldBy(ctx, t.ID.Hex(), t.Claim.ActorID); err != nil {
		return err
	}
	if _, err := a.Store.ReleaseBinding(ctx, sessionID, t.ID); err != nil {
		return err
	}
	return nil
}
