package reaction

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/utc"
)

// CodexModel is what a codex review shows as its reviewer: the session does not
// say which model it runs.
const CodexModel = "codex"

// CodexSessions finds the person's running Codex sessions and writes to them.
type CodexSessions interface {
	// Pick names the session to ask: open and reachable, in the task's project,
	// and none of those that did the work. "" = there is none now. *NotNow = there
	// is none, and only the day budget keeps a hosted one from starting.
	Pick(ctx context.Context, r *Record) (string, error)
	// Ask queues the request for the attempt's session, once however often it is
	// called. lost says why that session will not answer; "" = it still may.
	Ask(ctx context.Context, r *Record, a *Attempt, text string) (lost string, err error)
	// Drop ends what was started for an attempt that nobody waits for any more.
	Drop(ctx context.Context, r *Record, a *Attempt) error
}

// TaskRoom writes a request line in a task's room.
type TaskRoom interface {
	Request(ctx context.Context, taskKey, text string) error
}

// Codex asks a Codex session that already runs for a review. A runner cannot
// start one for a review, so unlike the Reviewer it waits for a session.
type Codex struct {
	Records  Records
	Sessions CodexSessions
	Room     TaskRoom
	Effects  *Effects
	Seats    *Seats
}

// Look asks a session if nobody is asked yet, and asks another one when the
// last can no longer answer. Over = the record is settled or replaced, Later =
// nobody is asked, because the day budget of the reviews is used up or another
// review of the task goes on. It is
// safe to repeat: the attempt is stored before its message is sent, and the
// message has the attempt's id.
func (c *Codex) Look(ctx context.Context, id bson.ObjectID) (Step, error) {
	r, err := asLaunched(ctx, c.Records, id)
	if err != nil {
		return Step{}, stopPutAside(ctx, err, c.dropRequest(ctx))
	}
	if over, oerr := c.over(ctx, r); over || oerr != nil {
		return Step{Outcome: Over}, oerr
	}
	if free, ferr := c.Seats.Free(ctx, r); ferr != nil || free.Outcome != Working {
		return free, ferr
	}
	a := r.Last()
	if a == nil || a.Problem != "" {
		sid, perr := c.Sessions.Pick(ctx, r)
		var later *NotNow
		if errors.As(perr, &later) {
			return Step{Outcome: Later, Why: later.Why}, nil
		}
		if perr != nil {
			return Step{}, fmt.Errorf("find a Codex session: %w", perr)
		}
		if sid == "" {
			return Step{Outcome: Working}, nil
		}
		a = &Attempt{RunID: bson.NewObjectID(), Model: CodexModel, Session: sid, StartedAt: utc.Now(), KeepsRequest: true}
		added, aerr := c.Records.AddAttempt(ctx, id, len(r.Attempts), a)
		if aerr != nil {
			return Step{}, aerr
		}
		if !added { // settled or replaced meanwhile; the next look sees it
			return Step{Outcome: Working}, nil
		}
	}
	if sat, serr := c.Seats.Sit(ctx, r, a); serr != nil || sat.Outcome != Working {
		return sat, serr
	}
	lost, err := c.Sessions.Ask(ctx, r, a, askText(r, a))
	if errors.Is(err, ErrPaused) {
		return Step{Outcome: Paused}, nil
	}
	if err != nil {
		return Step{}, fmt.Errorf("ask %s for a review: %w", a.Session, err)
	}
	if r, err = asLaunched(ctx, c.Records, id); err != nil {
		return Step{}, stopPutAside(ctx, err, c.dropRequest(ctx))
	}
	if r.stoppedEarly() {
		_, err = c.over(ctx, r)
		return Step{Outcome: Over}, err
	}
	if lost != "" {
		if _, err = c.Records.EndAttempt(ctx, id, a.RunID, lost); err != nil {
			return Step{}, err
		}
		return Step{Outcome: Working}, c.Seats.Leave(ctx, r, a)
	}
	return Step{Outcome: Working}, c.Effects.once(ctx, r, "room", func() error { return c.Room.Request(ctx, r.TaskKey, roomText(r, a)) })
}

// over reports whether the record is settled or replaced. The request of a
// replaced one is closed, so a session is asked anew if the commit is current
// again.
func (c *Codex) over(ctx context.Context, r *Record) (bool, error) {
	if a := r.Last(); r.Stale && a != nil {
		if err := c.Sessions.Drop(ctx, r, a); err != nil {
			return true, fmt.Errorf("drop the request to %s: %w", a.Session, err)
		}
		if _, err := c.Records.EndAttempt(ctx, r.ID, a.RunID, replacedBy); err != nil {
			return true, err
		}
		if err := c.Seats.Leave(ctx, r, a); err != nil {
			return true, err
		}
	}
	return r.Stale || r.State != StateRequested, nil
}

// Expire ends a record whose time is over. A verdict that came first stays.
// Later = it goes on, because only the day budget keeps a reviewer from being
// asked now: the budget may have run out after the last Look.
func (c *Codex) Expire(ctx context.Context, id bson.ObjectID) (Step, error) {
	r, err := asLaunched(ctx, c.Records, id)
	if err != nil {
		return Step{}, err
	}
	if over, oerr := c.over(ctx, r); over || oerr != nil {
		return Step{Outcome: Over}, oerr
	}
	a := r.Last()
	if a == nil || a.Problem != "" {
		var later *NotNow
		if _, err = c.Sessions.Pick(ctx, r); errors.As(err, &later) {
			return Step{Outcome: Later, Why: later.Why}, nil
		}
		if err != nil {
			return Step{}, fmt.Errorf("find a Codex session: %w", err)
		}
	}
	reason := fmt.Sprintf("no Codex session could be asked within %d hours", int(CodexTime.Hours()))
	if a != nil {
		reason = fmt.Sprintf("no verdict from a Codex session within %d hours", int(CodexTime.Hours()))
		if err = c.Sessions.Drop(ctx, r, a); err != nil {
			return Step{}, fmt.Errorf("drop the request to %s: %w", a.Session, err)
		}
		if _, err = c.Records.EndAttempt(ctx, id, a.RunID, "it gave no verdict in time"); err != nil {
			return Step{}, err
		}
	}
	var seen bson.ObjectID
	if a != nil {
		seen = a.RunID
	}
	_, err = c.Records.GiveUp(ctx, id, seen, StateExpired, reason)
	return Step{Outcome: Over}, err
}

// Limits of a codex review.
const (
	// CodexTime is how long the review waits for a session and its verdict. It
	// starts anew after a wait for the day budget.
	CodexTime = 24 * time.Hour
	// codexLookEvery is how often a waiting review looks for an open session and
	// checks the one it asked. A verdict wakes it at once.
	codexLookEvery = 5 * time.Minute
)

// askText is the message to the session. A repeated send is recognised by its
// text, so nothing in it may change later: what the review holds can.
func askText(r *Record, a *Attempt) string {
	var b strings.Builder
	who := "its tier"
	if r.Source == SourceProject {
		who = "its project"
	}
	fmt.Fprintf(&b, "please review %s, which was handed over. You did none of its work, so you are asked for the codex review %s wants.\n\n", r.TaskKey, who)
	fmt.Fprintf(&b, "Repo %s, commit %s", r.Repo, r.SHA)
	if n := len(r.Commits); n > 1 {
		fmt.Fprintf(&b, " with the %d commits reported before it (get_task lists them)", n-1)
	}
	b.WriteString(".\nRead the task with get_task, then the commit, in a checkout of your own if others work in the folder. Check the change against the task and its scenarios and look for bugs. Do not claim the task, change its files or its status.\n\n")
	fmt.Fprintf(&b, "Then post the verdict: review_task {\"task_key\":%q,\"review_id\":%q,\"session_id\":%q,\"verdict\":\"ok or back\",\"summary\":\"...\"}, with points for a back; the guide, topic review, says which findings go into follow_ups. Both ids are needed: the review is asked of your session only.\n", r.TaskKey, a.RunID.Hex(), a.Session)
	b.WriteString("What follows from the verdict is iamhero's to do; the answer of review_task says it.")
	return b.String()
}

func roomText(r *Record, a *Attempt) string {
	return fmt.Sprintf("Codex review of %s in %s: session %s was asked for a verdict.", r.ShortSHA(), r.Repo, a.Session)
}
