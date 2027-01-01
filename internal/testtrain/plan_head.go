package testtrain

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/utc"
)

// head is the train that the commit has for this hand-over; nil = the repo names no tests.
func (p *Planner) head(ctx context.Context, a *Asked, h *Head, have []Train) (*Train, error) {
	var tr *Train
	if i := slices.IndexFunc(have, func(t Train) bool { return t.Repo == h.Repo && t.SHA == h.SHA }); i >= 0 {
		// A failure moves the task too, which is another round: only a task that is in review
		// was handed over by a move.
		if tr = &have[i]; !tr.Stale && tr.HandOver == a.HandOver && (!a.InReview || tr.Round == a.Round) {
			return tr, nil
		}
	}
	kinds, err := p.Source.Kinds(ctx, a.TenantID, h.Repo)
	if err != nil {
		return nil, fmt.Errorf("read the kinds of tests of %s: %w", h.Repo, err)
	}
	if len(kinds) == 0 && tr == nil {
		return nil, nil
	}
	next := &Train{ID: bson.NewObjectID(), TenantID: a.TenantID, OwnerID: a.Person, TaskID: a.TaskID, Repo: h.Repo, SHA: h.SHA, AskedAt: utc.Now(), Round: a.Round, HandOver: a.HandOver}
	if tr != nil {
		next.ID = tr.ID
	}
	if len(kinds) == 0 {
		return next, nil
	}
	files, complete, err := p.Source.Files(ctx, a.TenantID, h)
	if err != nil {
		return nil, fmt.Errorf("read what %s changes: %w", h.SHA, err)
	}
	more, err := p.carried(ctx, a, h, tr, have)
	if err != nil {
		return nil, err
	}
	runs, err := p.Jobs.Of(ctx, a.TenantID, h.Repo, h.SHA)
	if err != nil {
		return nil, err
	}
	need := needed(kinds, files, complete)
	for _, k := range kinds {
		if !slices.Contains(more, k.Name) && !slices.ContainsFunc(need, func(n Kind) bool { return n.Name == k.Name }) {
			continue
		}
		k.Run = run(latest(runs, k.Name), tr != nil)
		if err = next.job(&k, a.Turn, utc.Now()).validate(); err != nil {
			return nil, err
		}
		next.Kinds = append(next.Kinds, k)
	}
	return next, nil
}

// run is the one that a train waits for. What failed, or nobody could run, runs once more
// when the task hands the commit over again; its old result stays for the other tasks.
func run(last *Job, again bool) int {
	switch {
	case last == nil:
		return 0
	case again && (last.State == Failed || last.State == Broken):
		return last.Run + 1
	}
	return last.Run
}

// carried are the kinds that the commit needs whatever it changes: those it had before,
// and those that did not pass on a commit it replaces. A fix may touch other files than
// the work that failed.
func (p *Planner) carried(ctx context.Context, a *Asked, h *Head, tr *Train, have []Train) ([]string, error) {
	var out []string
	if tr != nil {
		out = tr.names()
	}
	for i := range have {
		o := &have[i]
		if o.Stale || o.Repo != h.Repo || !a.replaces(o) {
			continue
		}
		runs, err := p.Jobs.Of(ctx, o.TenantID, o.Repo, o.SHA)
		if err != nil {
			return nil, err
		}
		js := jobsOf(o, runs)
		for _, k := range o.names() {
			if js[k] == nil || js[k].State != Passed {
				out = append(out, k)
			}
		}
	}
	return out, nil
}
