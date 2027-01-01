// Package taskread holds a task back from its first hand-out until its text was
// read: by a hosted Codex session, or an open one, that answers whether an agent
// can start with it. Which tasks can do without says their tier (no_architect).
//
// This file: the gate. start.go: when a text is read. answer.go: what the reader says.
package taskread

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Tiers reads the tier set of a project and corrects a predicted tier.
type Tiers interface {
	Active(ctx context.Context, projectID bson.ObjectID) (tasktier.Active, error)
	RecordReadTier(ctx context.Context, t *model.Task, gen, name, reason string) (bool, error)
}

// Comments writes the answer of a reader.
type Comments interface {
	CreateWithID(ctx context.Context, id bson.ObjectID, taskID, body, commentType string) (*model.Comment, error)
}

// Tasks reads the task as it is now.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*model.Task, error)
}

// Config is what the service needs; all fields are required.
type Config struct {
	Readings task.Readings
	Tasks    Tasks
	Tiers    Tiers
	Comments Comments
	// On reports whether the orchestrator of the project is on: only there a
	// dispatcher hands out tasks by rules, so only there tasks are held.
	On func(ctx context.Context, projectID bson.ObjectID) (bool, error)
}

// Service is the gate and the answers.
type Service struct{ cfg Config }

// New creates the service.
func New(cfg Config) (*Service, error) {
	if cfg.Readings == nil || cfg.Tasks == nil || cfg.Tiers == nil || cfg.Comments == nil || cfg.On == nil {
		return nil, errors.New("taskread: readings, tasks, tiers, comments and on are required")
	}
	return &Service{cfg: cfg}, nil
}

// Pass is a task that may be handed out. Skipped is set when its tier let it go
// without a reading.
type Pass struct {
	Skipped *model.ReadingSkip
	Note    string // the line about it, "" when there is nothing to say
	// Settle is the reading that sent the text back: only the step to settle it goes out,
	// see ForSession.
	Settle *bson.ObjectID
}

// needs reports whether the gate asks for a reading of t, whatever became of it.
func (s *Service) needs(ctx context.Context, t *model.Task) (bool, error) {
	tier, _, err := s.tierOf(ctx, t)
	return err == nil && tier != nil && !tier.NoArchitect, err
}

// tierOf is the tier that decides about t now, nil for a task the gate does not hold.
func (s *Service) tierOf(ctx context.Context, t *model.Task) (tier *tasktier.BeforeWork, version string, err error) {
	if t.WorkedOnBefore() {
		return nil, "", nil
	}
	on, err := s.cfg.On(ctx, t.ProjectID)
	if err != nil {
		return nil, "", fmt.Errorf("read whether the orchestrator is on: %w", err)
	}
	if !on {
		return nil, "", nil
	}
	set, err := s.cfg.Tiers.Active(ctx, t.ProjectID)
	if err != nil {
		return nil, "", fmt.Errorf("read the tier set: %w", err)
	}
	b := tasktier.TierBeforeWork(t.Tier, set.Set)
	// A guess does not overrule a reader that is at work or sent the text back. The
	// owner's tier does.
	if b.From == tasktier.FromPredicted && t.Reading.Holds(utc.Now()) {
		b.NoArchitect = false
	}
	return &b, set.Version, nil
}

// Check says whether a dispatcher may hand out t as it is in t, to sessionID ("" for a
// new run). The error says what to do first.
func (s *Service) Check(ctx context.Context, t *model.Task, sessionID string) (Pass, error) {
	p, err := s.check(ctx, t, sessionID)
	if err == nil && p.Settle != nil {
		return Pass{}, errx.Conflict(fmt.Sprintf("%s cannot be handed out: the review of its text sent it back, see comment %s. Its points are settled first: assign_task gives a session that step, and the new text is read again by itself", t.Key, p.Settle.Hex()))
	}
	return p, err
}

// check is Check with a text that was sent back as Pass.Settle.
func (s *Service) check(ctx context.Context, t *model.Task, sessionID string) (Pass, error) {
	r := t.Reading
	if r != nil && r.Outcome == model.ReadingReady && sessionID != "" && r.SessionID == sessionID {
		return Pass{}, ErrOwnReader.Wrap(errors.New(sessionID + " read " + t.Key))
	}
	tier, version, err := s.tierOf(ctx, t)
	if err != nil || tier == nil {
		return Pass{}, err
	}
	same := r != nil && r.Hash == t.TextHash()
	switch {
	case same && r.Outcome == model.ReadingReady: // also when the tier would not ask for it
		return Pass{}, nil
	case tier.NoArchitect:
		return Pass{Skipped: &model.ReadingSkip{Tier: tier.Name, From: tier.From, Version: version}, Note: tier.Passed() + ": its text was not reviewed before the work"}, nil
	case r == nil:
		return Pass{}, notRead(t, "nobody has read its text yet")
	case !same:
		return Pass{}, notRead(t, "its title, description or scenarios changed after they were read")
	case r.Outcome == model.ReadingBack:
		return Pass{Settle: &r.ID}, nil
	case r.ActiveAt(utc.Now()):
		return Pass{}, NewTextWait(true, fmt.Sprintf("%s cannot be handed out yet: session %s is reading its text. Its answer comes as a comment", t.Key, r.SessionID))
	case r.NoReader:
		return Pass{}, NewTextWait(true, fmt.Sprintf("%s cannot be handed out yet: its text has to be read first, and nobody could: %s. The orchestrator is told when a reader is there; an open Codex session listed for reviews can read it now (start_review with kind task and its session_id)", t.Key, r.Ended))
	case r.Ended != "":
		return Pass{}, notRead(t, "the reading of its text was ended: "+r.Ended)
	}
	return Pass{}, notRead(t, "the session that read its text gave no answer in time")
}

func notRead(t *model.Task, why string) error {
	return NewTextWait(false, fmt.Sprintf("%s cannot be handed out yet: %s, and it has to be read before the work. Call start_review with kind task and the reviewer Codex; its answer comes as a comment", t.Key, why))
}

// HandedOut records the hand-out that p allowed. Only the first one of a task counts.
func (s *Service) HandedOut(ctx context.Context, t *model.Task, p Pass) error {
	return s.cfg.Readings.HandedOut(ctx, t.ID, p.Skipped)
}
