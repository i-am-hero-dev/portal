package service

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
)

// repoLevel is the outcome of looking at the repo level: nothing (no default
// repo, or no file), a repo that was not read yet, or a stored read to apply.
type repoLevel struct {
	repo string
	row  *tasktier.RepoRead
}

func (r repoLevel) present() bool {
	return r.row != nil && (r.row.LastValid != nil || r.row.State == tasktier.ReadOK)
}

func (r repoLevel) version() string {
	if r.row == nil {
		return ""
	}
	if r.row.LastValid != nil {
		return r.row.LastValid.Version
	}
	return ""
}

// decided reports whether the repo level has the say: a valid file, a stale
// last-valid one, no valid read at all of a file that exists (unavailable), or
// a repo not read yet. A missing file, or no default repo, hands over to the
// lower levels.
func (r repoLevel) decided() bool {
	return r.reading() || (r.row != nil && r.row.State != tasktier.ReadMissing)
}

// fill sets a to the repo level's answer. Precondition: decided().
func (r repoLevel) fill(a *tasktier.Active) {
	if r.reading() {
		a.Source, a.Repo, a.Reading = tasktier.SourceUnavailable, r.repo, true
		return
	}
	row := r.row
	a.Repo, a.Issues, a.Problem = row.Repo, row.Issues, row.Problem
	if v := row.LastValid; v != nil {
		a.Source, a.Set, a.Version, a.SHA, a.ReadAt = tasktier.SourceRepo, v.Tiers, v.Version, v.SHA, v.ReadAt
		a.Stale = row.State != tasktier.ReadOK
		return
	}
	// A file exists but has never been valid or readable: nothing is in force.
	// The user's and project's sets are NOT used, or a broken rules file would
	// quietly turn into looser ones.
	a.Source = tasktier.SourceUnavailable
}

// reading: the project has a repo and its file was never read. What the file
// says is not known, so nothing is in force until the waiter has read it: the
// lower sets could be looser than the file.
func (r repoLevel) reading() bool { return r.repo != "" && r.row == nil }

// repoLevel is the stored read of the project's repo file. It never asks GitHub
// and writes nothing: the waiter (tierrefresh, through Refresher) keeps the row.
// A row of an earlier repo is not this project's rule any more. No repo, or no
// GitHub App to read it, gives an empty level.
func (s *Service) repoLevel(ctx context.Context, projectID bson.ObjectID) (repoLevel, error) {
	if !s.repoFiles {
		return repoLevel{}, nil
	}
	repo, err := s.projectRepo(ctx, projectID)
	if err != nil {
		return repoLevel{}, fmt.Errorf("project default repo: %w", err)
	}
	if repo == "" {
		return repoLevel{}, nil
	}
	memo := tasktier.RenderMemoOf(ctx)
	row, known := memo.Read(projectID)
	if !known {
		row, err = s.reads.Get(ctx, projectID)
		if errors.Is(err, tasktier.ErrNotFound) {
			row = nil
		} else if err != nil {
			return repoLevel{}, fmt.Errorf("read tier file cache: %w", err)
		}
		memo.SetRead(projectID, row)
	}
	if row != nil && row.Repo != repo {
		row = nil
	}
	return repoLevel{repo: repo, row: row}, nil
}
