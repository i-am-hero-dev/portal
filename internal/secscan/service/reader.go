package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/llm"
	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/modelread"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// Reader lets a model read new commits that it did not write. All fields are required.
type Reader struct {
	Scanner *Scanner
	Reads   secscan.Reads
	// Authors names the models that wrote a commit, helpers included; never an empty list
	// without an error: secscan.ErrAuthorUnknown.
	Authors func(ctx context.Context, repo, sha string) ([]string, error)
	// Pick names a model that is none of them, "" when nobody is left.
	Pick func(authors []string) string
	// MayRead returns errx.Conflict while the daily limit of reviews is used up.
	MayRead func(ctx context.Context, projectID bson.ObjectID) error
	LLM     llm.Client
}

// List lists the commits of a pinned repo that no model read in full yet.
func (r *Reader) List(ctx context.Context, in secscan.Input, projectID bson.ObjectID, out *secscan.Range, last bool) (*secscan.Range, error) {
	scan, err := r.Scanner.Store.Get(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out.From = scan.ReadCheckpoint(out.Repo)
	if out, err = r.Scanner.List(ctx, in, projectID, out, last); err != nil {
		return nil, err
	}
	done, err := r.Reads.ReadInFull(ctx, projectID, out.Repo, out.SHAs)
	if err != nil {
		return nil, err
	}
	out.SHAs = slices.DeleteFunc(out.SHAs, func(sha string) bool { return done[sha] })
	return out, nil
}

// Commit lets a model read one commit. What was read or paid before is not asked again.
func (r *Reader) Commit(ctx context.Context, in secscan.Input, projectID bson.ObjectID, a *secscan.ReadInput, last bool) (*secscan.ReadResult, error) {
	have, err := r.Reads.ReadOf(ctx, projectID, a.Repo, a.SHA)
	if err != nil {
		return nil, err
	}
	out := &secscan.ReadResult{Found: have.FoundSince(a.Since)}
	if have.DoneAt != nil { // the answer of an earlier try was lost
		out.Asked = true
		return out, nil
	}
	if err = r.Scanner.Store.AddFindings(ctx, have.Findings); err != nil { // an earlier try may have ended before
		return nil, err
	}
	parts, nothing, why, err := r.parts(ctx, in, projectID, a, last)
	if err != nil {
		return nil, err
	}
	out.Why = why
	if why == "" && !nothing {
		if err = r.ask(ctx, projectID, a, parts, have, out, last); err != nil {
			return nil, err
		}
	}
	if out.Why != "" {
		return out, nil
	}
	return out, r.Reads.CommitRead(ctx, projectID, a.Repo, a.SHA, r.Scanner.Now())
}

// parts are the questions about a commit, or why it cannot be asked about. nothing: it
// changed no file itself, as a clean merge. A changed binary file is no question, but is not nothing.
func (r *Reader) parts(ctx context.Context, in secscan.Input, projectID bson.ObjectID, a *secscan.ReadInput, last bool) (parts []modelread.Part, nothing bool, why string, err error) {
	gh, err := r.Scanner.GitHub.OpenScan(ctx, in.TenantID, projectID, a.Repo)
	if err != nil {
		return nil, false, "", err
	}
	c, err := gh.Commit(ctx, a.SHA)
	if err != nil && gaveUp(ctx, err, last) {
		logctx.L(ctx, r.Scanner.Logger).Warn("commit not given for a model", zap.String("repo", a.Repo), zap.String("sha", a.SHA), zap.Error(err))
		return nil, false, "GitHub does not give it", nil
	}
	if err != nil {
		return nil, false, "", fmt.Errorf("read commit %s: %w", a.SHA, err)
	}
	if !c.All {
		return nil, false, "it changes more files than GitHub lists", nil
	}
	files := c.Files
	if len(c.Parents) > 1 { // what a merge took over from a parent was read with that commit
		others, err := r.Scanner.others(ctx, gh, c, a.SHA, last)
		if err != nil {
			return nil, false, "", err
		}
		files = slices.DeleteFunc(slices.Clone(files), func(f secscan.File) bool {
			return slices.ContainsFunc(others, func(o *secscan.Commit) bool { return unchanged(f.Path, o) })
		})
	}
	for i := range files {
		if notAll(&files[i]) {
			return nil, false, "it has a change that is too large for GitHub to show", nil
		}
	}
	if parts, err = modelread.Parts(files); err != nil {
		return nil, false, "it is " + err.Error(), nil //nolint:nilerr // the only error says that it is too large
	}
	return parts, len(files) == 0, "", nil
}

// ask asks about every part that was not read yet. Without a part it only looks whether
// there is a model that may read the commit.
func (r *Reader) ask(ctx context.Context, projectID bson.ObjectID, a *secscan.ReadInput, parts []modelread.Part, have *model.Read, out *secscan.ReadResult, last bool) error {
	authors, err := r.Authors(ctx, a.Repo, a.SHA)
	switch {
	case errors.Is(err, secscan.ErrAuthorUnknown), err == nil && len(authors) == 0:
		out.Why = "its author is not known"
		return nil
	case err != nil && gaveUp(ctx, err, last):
		logctx.L(ctx, r.Scanner.Logger).Warn("author of a commit not looked up", zap.String("repo", a.Repo), zap.String("sha", a.SHA), zap.Error(err))
		out.Why = "its author could not be looked up, the next scan tries again"
		return nil
	case err != nil:
		return fmt.Errorf("authors of %s: %w", a.SHA, err)
	}
	reader := r.Pick(authors)
	if reader == "" {
		out.Why = "every model that could read it had a hand in it"
		return nil
	}
	key, err := r.Scanner.idKey(ctx, projectID)
	if err != nil {
		return err
	}
	for i := range parts {
		if slices.Contains(have.Parts, parts[i].ID) {
			continue
		}
		findings := func(points []modelread.Point) []model.Finding {
			found, now := make([]model.Finding, len(points)), r.Scanner.Now()
			for j, p := range points {
				found[j] = model.Finding{
					ProjectID: projectID, TenantID: tenant.MustGet(ctx), Repo: a.Repo, SHA: a.SHA, Rule: p.Rule, Path: shownPath(p.Path), Line: p.Line,
					PathID: pathID(key, projectID, p.Path), Model: reader, Note: p.Note, FoundAt: now,
				}
			}
			return found
		}
		found, err := r.answer(ctx, projectID, a, reader, &parts[i], have.Tries(parts[i].ID, reader), findings, out)
		if err != nil || out.Why != "" {
			return err
		}
		if err = r.Scanner.Store.AddFindings(ctx, found); err != nil {
			return err
		}
		out.Found += len(found)
	}
	return nil
}

// Move is Scanner.Move for the checkpoint of what a model read.
func (r *Reader) Move(ctx context.Context, projectID bson.ObjectID, g *secscan.Range) error {
	if g.From == g.Head {
		return nil
	}
	if err := r.Reads.MoveRead(ctx, projectID, g.Offs, g.ReadOffs, g.Repo, g.From, g.Head); err != nil && !errors.Is(err, secscan.ErrMoved) {
		return err
	}
	return nil
}

// Price adds to the result what the models cost since the scan began.
func (r *Reader) Price(ctx context.Context, projectID bson.ObjectID, res *model.Result) (err error) {
	res.Read.USD, res.Read.Unpriced, err = r.Reads.Spent(ctx, projectID, res.StartedAt)
	return err
}
