package service

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/rules"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/logmask"
)

// check runs the rules over what a commit adds. Against each of its parents a line has to
// be new, or to be in a file that the rule did not look at there because of its name.
// problem says what of the commit GitHub did not give.
func (s *Scanner) check(ctx context.Context, gh secscan.Repo, key []byte, projectID bson.ObjectID, c *secscan.Commit, sha string, last bool) (found []model.Finding, problem string, err error) {
	says := func(what string) {
		if problem == "" {
			problem = "commit " + sha[:8] + " " + what
		}
	}
	if !c.All {
		says("changes more files than GitHub lists")
	}
	hits, renamed, look := make([][]rules.Hit, len(c.Files)), make([]bool, len(c.Files)), false
	for i := range c.Files {
		f := &c.Files[i]
		lines := rules.Added(f.Patch)
		if notWhole(f) {
			says("has a change that is too large for GitHub to show")
		}
		hits[i] = rules.Check(f.Path, lines)
		renamed[i] = f.Was != "" && rules.Widens(f.Was, f.Path)
		look = look || len(hits[i]) > 0 || renamed[i]
	}
	if !look {
		return nil, problem, nil
	}
	var others []*secscan.Commit
	if len(c.Parents) > 1 {
		if others, err = s.others(ctx, gh, c, sha, last); err != nil {
			return nil, "", err
		}
	}
	for i := range c.Files {
		f := &c.Files[i]
		if slices.ContainsFunc(others, func(o *secscan.Commit) bool { return unchanged(f.Path, o) }) {
			continue
		}
		if renamed[i] {
			more, ok, err := s.newToRules(ctx, gh, sha, f, last)
			if err != nil {
				return nil, "", err
			}
			if !ok {
				says("renames a file that GitHub does not give")
			}
			for _, h := range more {
				if !slices.Contains(hits[i], h) { // an added line is there already
					hits[i] = append(hits[i], h)
				}
			}
		}
		had := make([]func(rules.Hit) bool, len(others))
		for i, o := range others {
			had[i] = inherited(f.Path, o)
		}
		for _, h := range hits[i] {
			if slices.ContainsFunc(had, func(in func(rules.Hit) bool) bool { return in(h) }) {
				continue
			}
			found = append(found, model.Finding{SHA: sha, Rule: h.Rule, Path: shownPath(f.Path), Line: h.Line, PathID: pathID(key, projectID, f.Path)})
		}
	}
	return found, problem, nil
}

// notWhole: GitHub cuts the difference of a large change, or leaves it out.
func notWhole(f *secscan.File) bool { return len(rules.Added(f.Patch)) < f.Added }

// notAll is notWhole for a reader who also has to see what was taken away, such as a check.
func notAll(f *secscan.File) bool {
	removed := 0
	for l := range strings.SplitSeq(f.Patch, "\n") {
		if strings.HasPrefix(l, "-") {
			removed++
		}
	}
	return notWhole(f) || removed < f.Removed
}

// shownPath is a path as it is stored and shown.
func shownPath(path string) string { return logmask.Secrets(path, "***") }

// newToRules returns what the rules find in the whole of a renamed file that did not look at
// it under the name before: no line of it has to be added for that.
func (s *Scanner) newToRules(ctx context.Context, gh secscan.Repo, sha string, f *secscan.File, last bool) (hits []rules.Hit, ok bool, err error) {
	text, err := gh.Text(ctx, f.Blob)
	if err != nil && gaveUp(ctx, err, last) {
		logctx.L(ctx, s.Logger).Warn("renamed file not read", zap.String("sha", sha), zap.String("blob", f.Blob), zap.Error(err))
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return slices.DeleteFunc(rules.Check(f.Path, rules.Lines(text)), func(h rules.Hit) bool { return rules.Fits(h.Rule, f.Was) }), true, nil
}

// unchanged says that a file is in the merge as it was in another parent.
func unchanged(path string, other *secscan.Commit) bool {
	return other.All && !slices.ContainsFunc(other.Files, func(f secscan.File) bool { return f.Path == path })
}

// inherited says which hits in a file that a merge changed came from another parent: the
// merge does not add the line at that place against it, and the rule looked at the file
// there, which may have had another name. All differences number the lines of the same
// merged file, so the number is enough. Where GitHub does not say all of that, none did:
// shown twice is better than lost.
func inherited(path string, other *secscan.Commit) func(rules.Hit) bool {
	none := func(rules.Hit) bool { return false }
	at := slices.IndexFunc(other.Files, func(f secscan.File) bool { return f.Path == path })
	if at < 0 { // not all files are listed: see unchanged
		return none
	}
	f := &other.Files[at]
	added := rules.Added(f.Patch)
	if len(added) < f.Added {
		return none
	}
	return func(h rules.Hit) bool {
		isNew := slices.ContainsFunc(added, func(l rules.Line) bool { return l.No == h.Line })
		return !isNew && rules.Fits(h.Rule, cmp.Or(f.Was, path))
	}
}

// others reads what a merge changed against its parents after the first. GitHub shows a
// merge against the first one, and so once more what the commits of the others brought.
func (s *Scanner) others(ctx context.Context, gh secscan.Repo, c *secscan.Commit, sha string, last bool) ([]*secscan.Commit, error) {
	var out []*secscan.Commit
	for _, parent := range c.Parents[1:] {
		o, err := gh.Against(ctx, parent, sha)
		if err != nil && gaveUp(ctx, err, last) {
			logctx.L(ctx, s.Logger).Warn("merge not compared", zap.String("sha", sha), zap.String("parent", parent), zap.Error(err))
			continue // all its findings stay
		}
		if err != nil {
			return nil, fmt.Errorf("compare merge %s: %w", sha, err)
		}
		out = append(out, o)
	}
	return out, nil
}

func (s *Scanner) keep(ctx context.Context, projectID bson.ObjectID, repo string, found []model.Finding) error {
	now := s.Now()
	for i := range found {
		found[i].ProjectID, found[i].Repo, found[i].FoundAt = projectID, repo, now
	}
	return s.Store.AddFindings(ctx, found)
}
