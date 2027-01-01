package mcpserver

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.uber.org/zap"

	"iamhero.dev/internal/search"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

const (
	// On production the query alone took 10 ms idle, then 330 KB have to be read: 20 ms was short.
	similarityBudget = 50 * time.Millisecond
	similarListed    = 3 // matches that a refusal names
)

// Only the lookup gets the shorter deadline. Never revive a cancelled create request.
func (s *Server) checkSimilar(ctx context.Context, in *CreateTaskIn, draft *taskmodel.Task, idx projectIndex) (string, string, error) {
	elapsed := utc.Stopwatch()
	lookup, cancel := context.WithTimeout(ctx, similarityBudget)
	defer cancel()
	var pool []*taskmodel.Task
	var err error
	if s.cfg.SearchQueries != nil {
		pool, err = s.cfg.SearchQueries.OpenCandidates(lookup, draft.ProjectID, draft.Title)
	} else {
		_, pool, err = s.searchPool(lookup, in.ProjectKey, false)
	}
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	if err != nil || lookup.Err() != nil {
		reason := "lookup failed"
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(lookup.Err(), context.DeadlineExceeded) {
			reason = "timeout"
		}
		if s.cfg.Logger != nil {
			logctx.L(ctx, s.cfg.Logger).Warn("duplicate check unavailable", zap.String("project", in.ProjectKey), zap.String("reason", reason), zap.Duration("elapsed", elapsed()), zap.Error(cmp.Or(err, lookup.Err())))
		}
		if len(in.SeparateFrom) != 0 || in.SeparateReason != "" {
			return "", "", errx.Validation("could not recheck separate_from (" + reason + "); nothing created, retry later")
		}
		return draft.Description, "Duplicate check unavailable (" + reason + "). The task was created; check search_tasks before adding more work.", nil
	}
	if s.cfg.Logger != nil {
		logctx.L(ctx, s.cfg.Logger).Info("duplicate check read", zap.String("project", in.ProjectKey), zap.Int("candidates", len(pool)), zap.Duration("elapsed", elapsed()))
	}
	capped := len(pool) >= task.MaxSearchCandidates
	related := declaredRelations(in)
	pool = slices.DeleteFunc(slices.Clone(pool), func(c *taskmodel.Task) bool { return related[strings.ToUpper(c.Key)] })
	body, err := separateTask(in, similarOpen(draft, pool, idx), draft.Description)
	if err == nil && capped {
		return body, "Duplicate check reached its candidate limit. The task was created; check older work manually.", nil
	}
	return body, "", err
}

// declaredRelations are the keys that the new task names as its parent, what it waits for
// or what it checks: such a task is meant to read like it.
func declaredRelations(in *CreateTaskIn) map[string]bool {
	keys := append([]string{in.ParentKey}, in.DependsOn...)
	for i := range in.Links {
		if in.Links[i].Kind == taskmodel.LinkChecks {
			keys = append(keys, in.Links[i].URL)
		}
	}
	out := map[string]bool{}
	for _, k := range keys {
		out[strings.ToUpper(strings.TrimSpace(k))] = true
	}
	return out
}

var incident = regexp.MustCompile(`(?i)\b(?:(?:https?://)?github\.com/[\w.-]+/[\w.-]+/pull/|pr\s*#|pull/|[a-z][a-z0-9]+-)\d+\b`)

// isReference says that a match of incident names a pull request or a task of one of the
// projects: UTF-8 or SHA-256 name no incident.
func isReference(v string, idx projectIndex) bool {
	prefix, _, isKey := strings.Cut(v, "-")
	// A repo's name may have a "-" too, but no task key has a "/".
	return !isKey || strings.Contains(v, "/") || idx.byKey(prefix) != nil
}

func references(t *taskmodel.Task, idx projectIndex) []string {
	s := t.Title + " " + t.Description[:min(len(t.Description), 4096)]
	var refs []string
	for _, v := range incident.FindAllString(s, 20) {
		if isReference(v, idx) {
			refs = append(refs, canonicalReference(v))
		}
	}
	return refs
}

// canonicalReference is a match of incident as it is compared: "demo-12", "pr#42", or
// "acme/web#42" for a pull request whose repository is named.
func canonicalReference(v string) string {
	v = strings.Join(strings.Fields(strings.ToLower(v)), "")
	if _, path, ok := strings.Cut(v, "github.com/"); ok {
		i := strings.LastIndex(path, "/pull/") // a repository may be named "pull"
		return path[:i] + "#" + path[i+len("/pull/"):]
	}
	return strings.Replace(v, "pull/", "pr#", 1)
}

// sameReference also matches a pull request without a repository to its number in one.
func sameReference(a, b string) bool {
	if a == b {
		return true
	}
	_, x, aPull := strings.Cut(a, "#")
	_, y, bPull := strings.Cut(b, "#")
	return aPull && bPull && x == y && (strings.HasPrefix(a, "pr#") || strings.HasPrefix(b, "pr#"))
}

func withoutReferences(title string, idx projectIndex) string {
	return incident.ReplaceAllStringFunc(title, func(v string) string {
		if isReference(v, idx) {
			return " "
		}
		return v
	})
}

func titleWords(title string) []string {
	query := search.RelatedQuery(&taskmodel.Task{Title: title})
	var words []string
	for _, word := range strings.Fields(query) {
		if utf8.RuneCountInString(word) >= 3 && !slices.Contains(words, word) {
			words = append(words, word)
		}
	}
	return words
}

// similarOpen are the open tasks that look like draft: the same title first, then the
// others, each oldest first, so activity on a task does not change which are named.
func similarOpen(draft *taskmodel.Task, pool []*taskmodel.Task, idx projectIndex) []*taskmodel.Task {
	words, refs := titleWords(draft.Title), references(draft, idx)
	var exact, near []*taskmodel.Task
	for _, c := range pool {
		if c.ProjectID != draft.ProjectID || taskmodel.IsClosed(c.Status) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(c.Title), strings.TrimSpace(draft.Title)) {
			exact = append(exact, c)
			continue
		}
		other := titleWords(c.Title)
		common := 0
		for _, w := range words {
			if slices.Contains(other, w) {
				common++
			}
		}
		// A cited pull request or task is no detail of the work: sameIncident judges those.
		if sharedDetails(withoutReferences(draft.Title, idx), withoutReferences(c.Title, idx)) ||
			common >= 2 && (10*common >= 7*max(len(words), len(other)) || sameIncident(draft, c, refs, idx)) {
			near = append(near, c)
		}
	}
	oldest := func(a, b *taskmodel.Task) int { return bytes.Compare(a.ID[:], b.ID[:]) }
	slices.SortFunc(exact, oldest)
	slices.SortFunc(near, oldest)
	return append(exact, near...)
}

func separateTask(in *CreateTaskIn, matches []*taskmodel.Task, body string) (string, error) {
	reason := strings.TrimSpace(in.SeparateReason)
	if len(matches) == 0 {
		if len(in.SeparateFrom) > 0 || reason != "" {
			return "", errx.Validation("no current matches: retry without separate_from and separate_reason")
		}
		return body, nil
	}
	var keys, labels []string
	more := ""
	if n := len(matches) - similarListed; n > 0 {
		matches, more = matches[:similarListed], fmt.Sprintf(" (%d more not listed)", n)
	}
	for _, m := range matches {
		keys = append(keys, m.Key)
		labels = append(labels, m.Key+" — "+m.Title)
	}
	slices.Sort(keys)
	given := slices.Clone(in.SeparateFrom)
	slices.Sort(given)
	if !slices.Equal(keys, given) || reason == "" || utf8.RuneCountInString(reason) > 500 {
		return "", errx.Validation("similar open work: [" + strings.Join(keys, ",") + "] " + strings.Join(labels, "; ") + more + ". Nothing created. Reuse existing work or retry with all listed keys in separate_from and explain the difference in separate_reason (1–500 characters).")
	}
	return strings.TrimSpace(body + "\n\nSeparate from " + strings.Join(keys, ", ") + ": " + reason), nil
}

// Match a shorter restatement with several anchors, including short units and numbers.
// Stems, so that a plural does not hide one; numbers alone are no anchors.
func sharedDetails(a, b string) bool {
	x, y := search.Stems(a), search.Stems(b)
	shared, words := 0, 0
	for _, w := range x {
		if !slices.Contains(y, w) {
			continue
		}
		shared++
		if strings.IndexFunc(w, unicode.IsLetter) >= 0 {
			words++
		}
	}
	return words >= 3 && shared >= 5 && shared*4 >= 3*min(len(x), len(y))
}
