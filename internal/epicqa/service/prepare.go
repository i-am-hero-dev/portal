package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/repofile"
	taskmodel "iamhero.dev/internal/task/model"
)

// plan is a round that is not stored yet.
type plan struct {
	round *model.Round
	tasks []*taskmodel.Task // the epic and its subtasks that count
	// finished: every subtask is done, and nobody cancelled the epic.
	finished bool
	why      string // what is missing, "" when nothing is so far
}

// sameAs reports whether o checked, or was to check, the same contract at the same commit.
func (p *plan) sameAs(o *model.Round) bool {
	return o != nil && o.SHA == p.round.SHA && p.round.Contract.Same(&o.Contract)
}

// freeze reads the contract and the commit: what tells one round from another.
func (s *Rounds) freeze(ctx context.Context, in *Ask, before *model.Round) (*plan, error) {
	epic, subs, contract, err := s.Epics.read(ctx, in.EpicID)
	if err != nil {
		return nil, err
	}
	r := &model.Round{
		ID: bson.NewObjectID(), TenantID: epic.TenantID, OwnerID: in.Person, ProjectID: epic.ProjectID, EpicID: epic.ID, EpicKey: epic.Key,
		Number: 1, State: model.StateWalking, Contract: contract, RunID: bson.NewObjectID(), CreatedAt: s.Now(),
	}
	if before != nil {
		r.After, r.Open = before.Number, model.WithDecisions(before.StillOpen(), epic)
	}
	subs = model.Counted(subs)
	p := &plan{round: r, tasks: append([]*taskmodel.Task{epic}, subs...)}
	if len(subs) == 0 {
		p.why = "the epic has no subtasks"
		return p, nil
	}
	for _, sub := range subs {
		if sub.Status != taskmodel.StatusDone {
			p.why = sub.Key + " is not done"
			return p, nil
		}
	}
	p.finished = epic.Status != taskmodel.StatusCancelled
	p.why, err = s.commit(ctx, r, p.tasks)
	return p, err
}

// equip finds the roles, the walker and a machine for it. why says what is missing.
func (s *Rounds) equip(ctx context.Context, in *Ask, p *plan) (why string, err error) {
	if p.why != "" {
		return p.why, nil
	}
	if why, err = s.roles(ctx, p.round); why != "" || err != nil {
		return why, err
	}
	if why, err = s.walker(ctx, p.round, in.Walker, p.tasks); why != "" || err != nil {
		return why, err
	}
	return s.Walks.Ready(ctx, p.round.ProjectID)
}

// commit finds the last merge of the epic in the repo of the app.
func (s *Rounds) commit(ctx context.Context, r *model.Round, tasks []*taskmodel.Task) (why string, err error) {
	repos, err := s.Repos(ctx, r.ProjectID)
	if err != nil {
		return "", fmt.Errorf("list the project's repos: %w", err)
	}
	if len(repos) == 0 {
		return "the project has no confirmed repo", nil
	}
	r.Repo = repos[0]
	if r.SHA, err = lastLanded(ctx, s.Merged, tasks, r.Repo); err != nil {
		return "", err
	}
	if r.SHA == "" {
		return "no commit of the epic is on the default branch of " + r.Repo, nil
	}
	return "", nil
}

func (s *Rounds) roles(ctx context.Context, r *model.Round) (why string, err error) {
	file, err := s.Profiles.ReadAt(ctx, ghinstall.PolicyRead(r.TenantID), r.Repo, r.SHA, model.ProfilePath)
	var no *repofile.Refusal
	if errors.As(err, &no) {
		return "no role has an account: " + model.ProfilePath + " of " + r.Repo + " could not be read: " + no.Error(), nil
	}
	if err != nil {
		return "", fmt.Errorf("read %s: %w", model.ProfilePath, err)
	}
	if r.Roles, err = model.ParseProfile(file.Data); err != nil {
		return err.Error(), nil
	}
	return "", nil
}

func (s *Rounds) walker(ctx context.Context, r *model.Round, named string, tasks []*taskmodel.Task) (why string, err error) {
	if r.Walker = named; named != "" {
		return "", nil
	}
	worked, err := s.Models.Worked(ctx, tasks)
	if errors.Is(err, reaction.ErrAuthorUnknown) {
		return "iamhero cannot name every model that worked on the epic or accepted a part of it (" + err.Error() + "), so the owner has to name the reviewer", nil
	}
	if err != nil {
		return "", fmt.Errorf("find who worked on the epic: %w", err)
	}
	if r.Walker = reaction.Independent(worked); r.Walker == "" {
		return "every model that can walk an app built or accepted a part of the epic (" + strings.Join(worked, ", ") + "), so the owner has to name the reviewer", nil
	}
	return "", nil
}
