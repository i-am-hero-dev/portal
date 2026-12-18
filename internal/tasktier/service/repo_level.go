package service

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// repoLevel is the outcome of looking at the repo level: nothing (no default
// repo, or no file), or a cache row to apply.
type repoLevel struct{ row *tasktier.RepoRead }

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
// last-valid one, or no valid read at all of a file that exists (unavailable).
// A missing file, or no default repo, hands over to the lower levels.
func (r repoLevel) decided() bool {
	return r.row != nil && r.row.State != tasktier.ReadMissing
}

// fill sets a to the repo level's answer. Precondition: decided().
func (r repoLevel) fill(a *tasktier.Active) {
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

// repoLevel brings the project's cache row up to date when it is stale and
// returns it. No default repo, no GitHub access wired, or a missing file all
// give an empty level.
func (s *Service) repoLevel(ctx context.Context, projectID bson.ObjectID) (repoLevel, error) {
	repo, err := s.repos.ProjectRepo(ctx, projectID)
	if err != nil {
		return repoLevel{}, fmt.Errorf("project default repo: %w", err)
	}
	row, err := s.reads.Get(ctx, projectID)
	if errors.Is(err, tasktier.ErrNotFound) {
		row = nil
	} else if err != nil {
		return repoLevel{}, fmt.Errorf("read tier file cache: %w", err)
	}
	if repo == "" || s.files == nil {
		if row != nil {
			// The default repo was removed: its cache is not this project's rule any more.
			if err := s.reads.Delete(ctx, projectID); err != nil {
				return repoLevel{}, fmt.Errorf("drop tier file cache: %w", err)
			}
		}
		return repoLevel{}, nil
	}
	if row != nil && row.Repo != repo {
		if err := s.reads.Delete(ctx, projectID); err != nil {
			return repoLevel{}, fmt.Errorf("drop tier file cache: %w", err)
		}
		row = nil
	}
	if row != nil && !row.CheckedAt.IsZero() && s.now().Sub(row.CheckedAt) < s.ttl {
		return repoLevel{row: row}, nil
	}
	row = s.refresh(ctx, projectID, repo, row)
	if err := s.reads.Put(ctx, row); err != nil {
		return repoLevel{}, fmt.Errorf("store tier file cache: %w", err)
	}
	return repoLevel{row: row}, nil
}

// refresh asks GitHub and folds the answer into the cache row. A failure to
// read never replaces a valid read: it only marks the row, so the last valid
// set stays in force as stale.
func (s *Service) refresh(ctx context.Context, projectID bson.ObjectID, repo string, old *tasktier.RepoRead) *tasktier.RepoRead {
	now := s.now()
	row := &tasktier.RepoRead{TenantID: tenant.Get(ctx), ProjectID: projectID, Repo: repo, CheckedAt: now}
	var known string
	if old != nil {
		row.HeadSHA, row.LastValid, known = old.HeadSHA, old.LastValid, old.HeadSHA
		if old.State != tasktier.ReadOK && old.State != tasktier.ReadInvalid {
			known = "" // a missing or failed read has no content to reuse
		}
	}
	got, err := s.files.ReadTierFile(ctx, tenant.Get(ctx), repo, known)
	switch {
	case err != nil:
		s.log.Warn("tier file read failed", zap.String("repo", repo), zap.Error(err))
		row.State, row.Problem = tasktier.ReadError, err.Error()
		if old != nil { // keep what we knew about the file
			row.Issues = old.Issues
			if old.State == tasktier.ReadMissing {
				// We already know there is no file: a GitHub hiccup must not
				// turn every project without a tier.yaml into "unavailable".
				row.State = tasktier.ReadMissing
			}
		}
	case got.Unchanged && old != nil:
		row.State, row.Issues, row.HeadSHA = old.State, old.Issues, got.HeadSHA
	case !got.Found:
		row.State, row.HeadSHA, row.LastValid = tasktier.ReadMissing, got.HeadSHA, nil
	default:
		row.HeadSHA = got.HeadSHA
		set, issues := tasktier.ParseYAML(got.Content)
		if len(issues) > 0 {
			row.State, row.Issues = tasktier.ReadInvalid, issues
			break
		}
		row.State = tasktier.ReadOK
		row.LastValid = &tasktier.ValidRead{Repo: repo, SHA: got.HeadSHA, Tiers: set, Version: set.Version(), ReadAt: now}
	}
	return row
}
