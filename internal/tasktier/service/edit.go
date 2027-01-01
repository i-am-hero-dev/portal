package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
)

// SaveUser replaces the user's set with the tier.yaml text. Invalid text
// stores nothing and comes back as issues with their lines.
func (s *Service) SaveUser(ctx context.Context, text string) ([]tasktier.Issue, error) {
	set, issues := tasktier.ParseYAML([]byte(text))
	if len(issues) > 0 {
		return issues, nil
	}
	if err := s.sets.PutUser(ctx, set); err != nil {
		return nil, fmt.Errorf("save user tier set: %w", err)
	}
	return nil, nil
}

// ResetUser puts the built-in set back as the user's own: a fresh copy, so the
// user's later edits never reach the built-in list.
func (s *Service) ResetUser(ctx context.Context) error {
	if err := s.sets.PutUser(ctx, tasktier.Builtin()); err != nil {
		return fmt.Errorf("reset user tier set: %w", err)
	}
	return nil
}

// SaveProject gives the project its own set from tier.yaml text; it replaces
// the user's set for this project whole.
func (s *Service) SaveProject(ctx context.Context, projectID bson.ObjectID, text string) ([]tasktier.Issue, error) {
	set, issues := tasktier.ParseYAML([]byte(text))
	if len(issues) > 0 {
		return issues, nil
	}
	if err := s.sets.PutProjectSet(ctx, projectID, set); err != nil {
		return nil, fmt.Errorf("save project tier set: %w", err)
	}
	return nil, nil
}

// CopyUserToProject starts the project's own set as a copy of the user's, the
// "copy my set into this project" action. The copy is independent: later edits
// to either one do not follow.
func (s *Service) CopyUserToProject(ctx context.Context, projectID bson.ObjectID) error {
	user, err := s.ownSet(ctx)
	if err != nil {
		return err
	}
	if err := s.sets.PutProjectSet(ctx, projectID, user.Clone()); err != nil {
		return fmt.Errorf("copy user tier set: %w", err)
	}
	return nil
}

// ClearProject removes the project's own set: the user's set applies again.
func (s *Service) ClearProject(ctx context.Context, projectID bson.ObjectID) error {
	if err := s.sets.ClearProjectSet(ctx, projectID); err != nil {
		return fmt.Errorf("clear project tier set: %w", err)
	}
	return nil
}

// SetGates turns the project's "tier gates" switch on or off. Off is the
// default and means tiers are only shown; on makes auto-merge and closing
// follow the effective tier (see gates.go).
func (s *Service) SetGates(ctx context.Context, projectID bson.ObjectID, on bool) error {
	if err := s.sets.SetGates(ctx, projectID, on); err != nil {
		return fmt.Errorf("set tier gates: %w", err)
	}
	return nil
}

// RepoPushed notes that the default branch of repo moved to sha, so the stored
// reads of tier.yaml are known to be behind until the next one.
func (s *Service) RepoPushed(ctx context.Context, repo, sha string) error {
	if err := s.reads.MarkPushed(ctx, strings.ToLower(repo), sha, s.now()); err != nil {
		return fmt.Errorf("note push for the tier file cache: %w", err)
	}
	return nil
}

// OnProjectDeleted drops what the tier feature keeps for a deleted project:
// its own set and gates switch, and the cached read of its repo file. Both
// deletes are tried so one failure does not leave the other behind.
func (s *Service) OnProjectDeleted(ctx context.Context, projectID bson.ObjectID) error {
	rowErr := s.sets.DeleteProject(ctx, projectID)
	readErr := s.reads.Delete(ctx, projectID)
	return errors.Join(rowErr, readErr)
}
