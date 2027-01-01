package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
)

// gateTries bounds the retries while others change the approvals of a commit.
const gateTries = 5

// ApproveOfAgent is Approve for an orchestrator run: once a person withdrew an
// approval of the commit, only a person approves it again (ErrPersonSaidNo).
// The insert decides that by itself: it needs the commit's RunGate, and a
// withdrawal has taken it. An approval of a run that is in force is returned as
// it is.
func (s *Service) ApproveOfAgent(ctx context.Context, projectID bson.ObjectID, sha, reason string) (*model.Mark, error) {
	full, _, err := s.commit(ctx, projectID, sha)
	if err != nil {
		return nil, err
	}
	// Withdrawals from before the gate do not have it; there are no new ones.
	no, err := s.cfg.Marks.Withdrawn(ctx, projectID, full)
	if err != nil {
		return nil, err
	}
	if no {
		return nil, release.ErrPersonSaidNo
	}
	for range gateTries {
		m, err := s.mark(ctx, projectID, &model.Mark{Kind: model.KindApproval, SHA: full, Reason: reason, RunGate: true})
		if !errors.Is(err, release.ErrGateTaken) {
			return m, err
		}
		has, err := s.cfg.Marks.Gate(ctx, projectID, full)
		if errors.Is(err, release.ErrNoMark) { // an agent has just ended it
			continue
		}
		if err != nil {
			return nil, err
		}
		if has.Open() {
			return has, nil
		}
		return nil, release.ErrPersonSaidNo
	}
	return nil, release.ErrGateTaken
}

// withdraw ends an approval for a person and takes the RunGate of the commit in
// the same write. An approval in force of an orchestrator run ends first and
// keeps the gate: the "no" of a person is about the commit.
func (s *Service) withdraw(ctx context.Context, m *model.Mark, who *actor.Actor) (*model.Mark, error) {
	for range gateTries {
		out, err := s.cfg.Marks.Clear(ctx, m.ProjectID, m.ID, who, s.now(), true)
		if !errors.Is(err, release.ErrGateTaken) {
			return out, err
		}
		has, err := s.cfg.Marks.Gate(ctx, m.ProjectID, m.SHA)
		if errors.Is(err, release.ErrNoMark) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !has.Open() { // an earlier "no" has it, for good
			return s.cfg.Marks.Clear(ctx, m.ProjectID, m.ID, who, s.now(), false)
		}
		if _, err = s.cfg.Marks.Clear(ctx, m.ProjectID, has.ID, who, s.now(), true); err != nil && !errors.Is(err, release.ErrNoMark) {
			return nil, err
		}
	}
	return nil, release.ErrGateTaken
}
