package service

import (
	"context"
	"slices"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prcommits"
	"iamhero.dev/internal/prtasks"
	"iamhero.dev/pkg/tenant"
)

// readAtOnce reads GitHub's list at each event, as the waiter does a moment later.
type readAtOnce struct {
	w       *branchWorld
	looks   *askedLooks
	closes  delivery.MergeLooks // looks when it is nil
	list    []prcommits.Commit  // without parents: each on top of the one before
	past    []prcommits.Commit  // the history of the head
	err     error               // of Pull
	during  func()              // while GitHub answers
	live    *model.Live         // of the pull request on GitHub; nil: as the event has it
	base    string              // the commit the base branch is at
	diff    []prcommits.Commit  // what the head has and the base has not; nil: no compare
	unknown bool                // GitHub cannot compare the base and the head
	older   int                 // commits of diff that GitHub does not list, before the others
	told    model.PR
	behind  bool
	more    int  // commits of the pull request that are not listed
	last    bool // as the last read of the workflow
	reads   int
}

func (r *readAtOnce) PRCommits(context.Context, string, string, int) ([]prcommits.Commit, error) {
	r.reads++
	if f := r.during; f != nil {
		r.during = nil
		f()
	}
	return onEach(r.list), nil
}

func (r *readAtOnce) Between(_ context.Context, _, _, base, _ string) ([]prcommits.Commit, int, error) {
	if f := r.during; f != nil {
		r.during = nil
		f()
	}
	switch {
	case r.unknown:
		return nil, -1, nil
	case r.diff == nil || base != r.base:
		return onEach(r.list), len(r.list), nil
	}
	return onEach(r.diff), len(r.diff) + r.older, nil
}

func (r *readAtOnce) History(context.Context, string, string, string) ([]prcommits.Commit, error) {
	return r.past, nil
}

func onEach(list []prcommits.Commit) []prcommits.Commit {
	if slices.ContainsFunc(list, func(c prcommits.Commit) bool { return len(c.Parents) > 0 }) {
		return list
	}
	list = slices.Clone(list)
	for i := 1; i < len(list); i++ {
		list[i].Parents = []string{list[i-1].SHA}
	}
	return list
}

func (r *readAtOnce) Pull(context.Context, string, string, int) (model.LivePull, error) {
	if r.err != nil {
		return model.LivePull{}, r.err
	}
	p := model.LivePull{Live: r.told.Live(), Merge: r.told.MergeSHA, Commits: len(r.list) + r.more, BaseSHA: r.base}
	if r.live != nil {
		if p.Live, p.Merge = *r.live, ""; p.State == model.PRMerged {
			p.Merge = sha("c")
		}
	}
	return p, nil
}

func (r *readAtOnce) Read(ctx context.Context, projectID bson.ObjectID, projectKey string, pr *model.PR) error {
	r.told = *pr
	a := &prtasks.Activity{GitHub: r, Pulls: r, Records: r.w.store, Tasks: r.w.tasks, Merged: r.closes}
	if r.closes == nil {
		a.Merged = r.looks
	}
	got, err := a.Run(ctx, prtasks.Input{TenantID: tenant.MustGet(ctx), ProjectID: projectID, ProjectKey: projectKey, PR: *pr, Last: r.last})
	r.behind = got.Behind
	return err
}

func commit(letter, message string) prcommits.Commit {
	return prcommits.Commit{SHA: sha(letter), Message: message}
}

// lists has GitHub list these commits, each on top of the one before, for every pull request.
func (w *branchWorld) lists(commits ...prcommits.Commit) {
	w.svc.SetPRTasks(&readAtOnce{w: w, looks: &askedLooks{}, list: commits})
}

// sharedWorld has #4 of the second task open, with a commit of each task.
func sharedWorld(t *testing.T) (*branchWorld, *readAtOnce) {
	t.Helper()
	w, looks := newBranchWorld(t), &askedLooks{}
	r := &readAtOnce{w: w, looks: looks, list: []prcommits.Commit{commit("a", "fix: one (DEMO-1)"), commit("b", "fix: two (DEMO-2)")}}
	w.svc.SetMergeLooks(looks)
	w.svc.SetPRTasks(r)
	w.shared("opened", "b")
	return w, r
}

func (w *branchWorld) shared(action, head string) {
	w.pull(delivery.PullRequest{Number: 4, Action: action, Title: "DEMO-2: two small ones", HeadBranch: "hero/DEMO-2", HeadSHA: sha(head), BaseBranch: "main"})
}

func (w *branchWorld) open(key string) int { return len(w.rec(key).OpenPRs()) }

func (r *readAtOnce) ReadIfNew(ctx context.Context, projectID bson.ObjectID, key string, pr *model.PR) error {
	return r.Read(ctx, projectID, key, pr)
}
