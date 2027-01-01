package service

import (
	"context"
	"maps"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// Commits answers which commits are on production from the stored records.
type Commits struct {
	Storage interface {
		ByTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Delivery, error)
		OpenPRsOf(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Delivery, error)
		delivery.DeployedRepos
	}
}

// CommitsLive is Commits.CommitsLive.
func (s *Service) CommitsLive(ctx context.Context, shas map[bson.ObjectID][]string) (map[bson.ObjectID]map[string]bool, error) {
	return Commits{Storage: s.cfg.Storage}.CommitsLive(ctx, shas)
}

// CommitsLive tells for each task which of the given commits are on
// production, with one query. A commit that is not in the task's record is
// missing from the answer. It is asked only about tasks the caller has read.
func (c Commits) CommitsLive(ctx context.Context, shas map[bson.ObjectID][]string) (map[bson.ObjectID]map[string]bool, error) {
	list, err := c.Storage.ByTasks(ctx, slices.Collect(maps.Keys(shas)))
	if err != nil {
		return nil, err
	}
	out := make(map[bson.ObjectID]map[string]bool, len(list))
	for i := range list {
		d, states := &list[i], map[string]bool{}
		for _, sha := range shas[d.TaskID] {
			if live, known := d.CommitLive(sha); known {
				states[sha] = live
			}
		}
		out[d.TaskID] = states
	}
	return out, nil
}

// OpenPulls is Commits.OpenPulls.
func (s *Service) OpenPulls(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID][]task.OpenPull, error) {
	return Commits{Storage: s.cfg.Storage}.OpenPulls(ctx, taskIDs)
}

// CommitRepos is Commits.CommitRepos.
func (s *Service) CommitRepos(ctx context.Context, taskID bson.ObjectID) (map[string]string, error) {
	return Commits{Storage: s.cfg.Storage}.CommitRepos(ctx, taskID)
}

// CommitRepos implements task.CommitRepos from the pushes and pull requests of the task.
func (c Commits) CommitRepos(ctx context.Context, taskID bson.ObjectID) (map[string]string, error) {
	list, err := c.Storage.ByTasks(ctx, []bson.ObjectID{taskID})
	if err != nil || len(list) == 0 {
		return nil, err
	}
	out := map[string]string{}
	for i := range list[0].PRs {
		pr := &list[0].PRs[i]
		for _, sha := range append([]string{pr.HeadSHA, pr.MergeSHA}, pr.OldHeads...) {
			out[sha] = pr.Repo
		}
	}
	for i := range list[0].Commits {
		out[list[0].Commits[i].SHA] = list[0].Commits[i].Repo
	}
	delete(out, "")
	return out, nil
}

// AwaitsDeploy is Commits.AwaitsDeploy.
func (s *Service) AwaitsDeploy(ctx context.Context, taskID bson.ObjectID) (bool, error) {
	return Commits{Storage: s.cfg.Storage}.AwaitsDeploy(ctx, taskID)
}

// AwaitsDeploy implements task.PullStates.
func (c Commits) AwaitsDeploy(ctx context.Context, taskID bson.ObjectID) (bool, error) {
	list, err := c.Storage.ByTasks(ctx, []bson.ObjectID{taskID})
	if err != nil || len(list) == 0 {
		return false, err
	}
	deployed, err := c.Storage.DeployedRepos(ctx, list[0].ProjectID, list[0].NotLiveRepos())
	if err != nil {
		return false, err
	}
	list[0].SetDeployed(deployed) // a library merge does not hold the checks back
	return list[0].AwaitsDeploy(), nil
}

// ToDeploy is Commits.ToDeploy.
func (s *Service) ToDeploy(ctx context.Context, taskID bson.ObjectID) ([]task.OpenPull, error) {
	return Commits{Storage: s.cfg.Storage}.ToDeploy(ctx, taskID)
}

// ToDeploy implements task.PullStates.
func (c Commits) ToDeploy(ctx context.Context, taskID bson.ObjectID) ([]task.OpenPull, error) {
	list, err := c.Storage.ByTasks(ctx, []bson.ObjectID{taskID})
	if err != nil || len(list) == 0 {
		return nil, err
	}
	left, err := delivery.ToDeploy(ctx, c.Storage, &list[0])
	if err != nil {
		return nil, err
	}
	var out []task.OpenPull
	for _, p := range left {
		out = append(out, task.OpenPull{Repo: p.Repo, Number: p.Number, Head: p.HeadSHA})
	}
	return out, nil
}

// OpenPulls implements task.OpenPulls. A pull request from a fork is left out:
// anybody can name a task in one.
func (c Commits) OpenPulls(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID][]task.OpenPull, error) {
	list, err := c.Storage.OpenPRsOf(ctx, taskIDs)
	if err != nil {
		return nil, err
	}
	out := map[bson.ObjectID][]task.OpenPull{}
	for i := range list {
		own := list[i].OwnPRs()
		for _, pr := range list[i].OpenPRs() {
			out[list[i].TaskID] = append(out[list[i].TaskID], task.OpenPull{Repo: pr.Repo, Number: pr.Number, Head: pr.HeadSHA, Own: slices.Contains(own, pr)})
		}
	}
	return out, nil
}

// OpenHeads is Commits.OpenHeads.
func (s *Service) OpenHeads(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]taskmodel.PullHeads, error) {
	return Commits{Storage: s.cfg.Storage}.OpenHeads(ctx, taskIDs)
}

// OpenHeads returns the ends of the tasks' own open pull requests, with
// one query. A task without one is missing.
func (c Commits) OpenHeads(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]taskmodel.PullHeads, error) {
	list, err := c.Storage.OpenPRsOf(ctx, taskIDs)
	if err != nil {
		return nil, err
	}
	out := map[bson.ObjectID]taskmodel.PullHeads{}
	for i := range list {
		open := list[i].OwnPRs()
		if len(open) == 0 {
			continue
		}
		heads := taskmodel.PullHeads{Replaced: replacedIn(list[i].MergedOwnPRs())} // it stays so after the merge
		maps.Copy(heads.Replaced, replacedIn(open))                                // what is open now says more than what was merged
		for _, pr := range open {
			heads.Last = append(heads.Last, pr.HeadSHA)
			delete(heads.Replaced, pr.HeadSHA)
		}
		out[list[i].TaskID] = heads
	}
	return out, nil
}

// replacedIn has for each earlier last commit of the pull requests those that are there now.
// One that is the last commit of any of them, such as one that came back, is not replaced.
func replacedIn(prs []*model.PR) map[string][]string {
	by := map[string][]string{}
	for _, pr := range prs {
		for _, old := range pr.OldHeads {
			by[old] = append(by[old], pr.HeadSHA)
		}
	}
	for _, pr := range prs {
		delete(by, pr.HeadSHA)
	}
	return by
}
