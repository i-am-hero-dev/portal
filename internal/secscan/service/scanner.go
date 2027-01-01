// Package service does the steps of a security scan and keeps its setting.
package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// maxCommits is how many commits of a repo one scan reads. Each costs a request, and
// GitHub gives an installation 5000 an hour for everything.
const maxCommits = 2000

// Scanner does the steps of a scan. Each can be repeated.
type Scanner struct {
	Store  secscan.Store
	GitHub secscan.GitHub
	// Repos lists the confirmed repos of a project.
	Repos func(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	// Alive returns errx.NotFound for a deleted project.
	Alive func(ctx context.Context, projectID bson.ObjectID) error
	// Changed wakes the open pages of the project.
	Changed func(ctx context.Context, projectID bson.ObjectID)
	// Reports gets one report of every scan whose result is stored.
	Reports secscan.Reports
	// PageURL is the address of the page of a project.
	PageURL func(projectID bson.ObjectID) string
	Now     func() time.Time
	Logger  *zap.Logger
	// Keys seals the key that makes the ids of paths whose names are hidden.
	Keys *crypto.Keyring
	// CanAsk: this iamhero can ask a model.
	CanAsk bool
}

// Due lists the projects whose next scan should start now.
func (s *Scanner) Due(ctx context.Context) ([]secscan.Input, error) {
	scans, err := s.Store.On(ctx)
	if err != nil {
		return nil, err
	}
	var out []secscan.Input
	now := s.Now()
	for i := range scans {
		if scans[i].Due(now) {
			out = append(out, secscan.Input{TenantID: scans[i].TenantID, ProjectID: scans[i].ProjectID.Hex()})
		}
	}
	return out, nil
}

// Begin says what a scan has to read.
func (s *Scanner) Begin(ctx context.Context, projectID bson.ObjectID) (*secscan.Plan, error) {
	at := s.Now()
	scan, err := s.Store.Get(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if !scan.Due(at) {
		return &secscan.Plan{Over: true}, nil
	}
	if err = s.Alive(ctx, projectID); err != nil {
		if xe := (*errx.Error)(nil); errors.As(err, &xe) && xe.Kind() == errx.KindNotFound {
			return &secscan.Plan{Over: true}, nil
		}
		return nil, err
	}
	repos, err := s.Repos(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("repos of the project: %w", err)
	}
	return &secscan.Plan{At: at, Offs: scan.Offs, Repos: repos, Models: scan.Models && s.CanAsk, ReadOffs: scan.ReadOffs}, nil
}

// Pin fixes where the scan reads a repo from and up to. The workflow pins every repo
// before it reads one, so a push during the scan belongs to the next.
func (s *Scanner) Pin(ctx context.Context, in secscan.Input, projectID bson.ObjectID, repo string) (*secscan.Range, error) {
	scan, err := s.Store.Get(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := &secscan.Range{Repo: repo, From: scan.Checkpoint(repo)}
	gh, err := s.GitHub.OpenScan(ctx, in.TenantID, projectID, repo)
	if errors.Is(err, secscan.ErrNoAccess) {
		out.Problem = "the iamhero GitHub App cannot read this repo"
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if out.Head, err = gh.Head(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// List adds the commits of a pinned range. A repo that was never read has none: its head
// is stored, and what comes after it is read from then on. On the last try a list that
// GitHub does not give is a problem that a person can pass.
func (s *Scanner) List(ctx context.Context, in secscan.Input, projectID bson.ObjectID, out *secscan.Range, last bool) (*secscan.Range, error) {
	if out.From == "" || out.From == out.Head {
		return out, nil
	}
	gh, err := s.GitHub.OpenScan(ctx, in.TenantID, projectID, out.Repo)
	if err != nil {
		return nil, err
	}
	shas, total, known, err := gh.Between(ctx, out.From, out.Head, maxCommits)
	switch {
	case errors.Is(err, secscan.ErrUnreadable):
		out.Problem, out.Lasting = "the list of its new commits is too large to read", true
	case err != nil && last && ctx.Err() == nil && !limited(err):
		logctx.L(ctx, s.Logger).Warn("new commits not listed", zap.String("repo", out.Repo), zap.Error(err))
		out.Problem, out.Lasting = "GitHub does not list its new commits", true
	case err != nil:
		return nil, err
	case !known:
		out.Problem, out.Lasting = "the last commit that was read is gone from the repo", true
	case total > maxCommits:
		out.Problem, out.Lasting = fmt.Sprintf("%d new commits are more than one scan reads (%d)", total, maxCommits), true
	default:
		out.SHAs = shas
	}
	if !out.Lasting {
		return out, nil
	}
	return out, lasting(ctx, gh, out)
}

// Lasting says whether a person may go on after the commits of a range that was not
// read in full.
func (s *Scanner) Lasting(ctx context.Context, in secscan.Input, projectID bson.ObjectID, r *secscan.Range) (*secscan.Range, error) {
	gh, err := s.GitHub.OpenScan(ctx, in.TenantID, projectID, r.Repo)
	if err != nil {
		return nil, err
	}
	return r, lasting(ctx, gh, r)
}

// lasting: a forced push meanwhile may have taken the pinned head out of the branch.
// Nobody should go on from there: the next scan pins another.
func lasting(ctx context.Context, gh secscan.Repo, r *secscan.Range) (err error) {
	r.Lasting, err = gh.Stands(ctx, r.Head)
	if err == nil && !r.Lasting {
		r.Problem = "its history was rewritten during the scan; the next scan tries again"
	}
	return err
}

// Read checks some commits and stores what the rules find. A commit that cannot be
// read in full is a problem and does not stop the others. An error of GitHub is one
// only on the last try, and never a limit, which has nothing to do with the commit.
func (s *Scanner) Read(ctx context.Context, in secscan.Input, projectID bson.ObjectID, b *secscan.Batch, last bool) (*secscan.BatchResult, error) {
	gh, err := s.GitHub.OpenScan(ctx, in.TenantID, projectID, b.Repo)
	if err != nil {
		return nil, err
	}
	key, err := s.idKey(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := &secscan.BatchResult{}
	for _, sha := range b.SHAs {
		c, err := gh.Commit(ctx, sha)
		if err != nil && gaveUp(ctx, err, last) {
			logctx.L(ctx, s.Logger).Warn("commit not scanned", zap.String("repo", b.Repo), zap.String("sha", sha), zap.Error(err))
			out.Skipped++
			if out.Problem == "" {
				out.Problem = "GitHub does not give commit " + sha[:8]
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read commit %s: %w", sha, err)
		}
		found, problem, err := s.check(ctx, gh, key, projectID, c, sha, last)
		if err != nil {
			return nil, err
		}
		if out.Problem == "" {
			out.Problem = problem
		}
		if err = s.keep(ctx, projectID, b.Repo, found); err != nil {
			return nil, err
		}
		out.Found += len(found)
	}
	return out, nil
}

// gaveUp says that trying again would not help: GitHub cannot give it, or this was the last
// try. A limit is never the fault of what was asked for.
func gaveUp(ctx context.Context, err error, last bool) bool {
	return errors.Is(err, secscan.ErrUnreadable) || last && ctx.Err() == nil && !limited(err)
}

func limited(err error) bool {
	var l interface{ RetryAfter() time.Duration }
	return errors.As(err, &l)
}

// Move sets the checkpoint of a range that was read in full. One that another scan
// has moved meanwhile stays, and so does one of a scan that was turned off.
func (s *Scanner) Move(ctx context.Context, projectID bson.ObjectID, r *secscan.Range) error {
	if r.From == r.Head {
		return nil
	}
	if err := s.Store.Move(ctx, projectID, r.Offs, r.Repo, r.From, r.Head); err != nil && !errors.Is(err, secscan.ErrMoved) {
		return err
	}
	return nil
}
