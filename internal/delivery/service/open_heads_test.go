package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

type openRecords []model.Delivery

func (r openRecords) ByTasks(context.Context, []bson.ObjectID) ([]model.Delivery, error) {
	return r, nil
}
func (openRecords) DeployedRepos(context.Context, bson.ObjectID, []string) ([]string, error) {
	return nil, nil
}
func (r openRecords) OpenPRsOf(context.Context, []bson.ObjectID) ([]model.Delivery, error) {
	return r, nil
}

// A commit that a push brought back is the last one again, not a replaced one.
func TestCommits_OpenHeads_ACommitCameBack(t *testing.T) {
	id := bson.NewObjectID()
	heads, err := Commits{Storage: openRecords{{TaskID: id, TaskKey: "DEMO-1", PRs: []model.PR{
		{Repo: "acme/app", Number: 3, State: model.PROpen, Branch: "hero/DEMO-1", HeadSHA: sha("a"), OldHeads: []string{sha("a"), sha("d")}},
	}}}}.OpenHeads(t.Context(), []bson.ObjectID{id})
	require.NoError(t, err)
	assert.Equal(t, taskmodel.PullHeads{Last: []string{sha("a")}, Replaced: map[string][]string{sha("d"): {sha("a")}}}, heads[id])
}

// The second pull request is merged: its head is no last commit any more, but the commit that
// a push replaced there still has the one that was merged in its place.
func TestCommits_OpenHeads_AMergedPullRequest(t *testing.T) {
	id := bson.NewObjectID()
	rec := model.Delivery{TaskID: id, TaskKey: "DEMO-1", PRs: []model.PR{
		{Repo: "acme/app", Number: 3, State: model.PROpen, Branch: "hero/DEMO-1", HeadSHA: sha("a")},
		{Repo: "acme/site", Number: 4, State: model.PRMerged, Branch: "hero/DEMO-1", HeadSHA: sha("c"), OldHeads: []string{sha("b"), sha("c")}},
		{Repo: "acme/site", Number: 5, State: model.PRMerged, Branch: "hero/DEMO-1", Fork: true, HeadSHA: sha("e"), OldHeads: []string{sha("d")}},
		{Repo: "acme/site", Number: 6, State: model.PRMerged, Branch: "other", HeadSHA: sha("f"), OldHeads: []string{sha("9")}},
	}}
	heads, err := Commits{Storage: openRecords{rec}}.OpenHeads(t.Context(), []bson.ObjectID{id})
	require.NoError(t, err)
	assert.Equal(t, taskmodel.PullHeads{Last: []string{sha("a")}, Replaced: map[string][]string{sha("b"): {sha("c")}}}, heads[id])
}

// A commit that a merged pull request had too: what an open one says of it counts.
func TestCommits_OpenHeads_AReusedCommit(t *testing.T) {
	pr := func(number int, state, head string, old ...string) model.PR {
		return model.PR{Repo: "acme/app", Number: number, State: state, Branch: "hero/DEMO-1", HeadSHA: head, OldHeads: old}
	}
	x := pr(1, model.PROpen, sha("a"))
	for name, tc := range map[string]struct {
		prs  []model.PR
		last []string
		now  []string // in the place of b
	}{
		"a merged one replaced it too":               {prs: []model.PR{x, pr(3, model.PROpen, sha("c"), sha("b")), pr(2, model.PRMerged, sha("d"), sha("b"))}, last: []string{sha("a"), sha("c")}, now: []string{sha("c")}},
		"a merged one ended with it":                 {prs: []model.PR{x, pr(3, model.PROpen, sha("c"), sha("b")), pr(2, model.PRMerged, sha("b"))}, last: []string{sha("a"), sha("c")}, now: []string{sha("c")}},
		"two open ones replaced it":                  {prs: []model.PR{x, pr(3, model.PROpen, sha("c"), sha("b")), pr(4, model.PROpen, sha("d"), sha("b"))}, last: []string{sha("a"), sha("c"), sha("d")}, now: []string{sha("c"), sha("d")}},
		"an open one ends with it":                   {prs: []model.PR{x, pr(3, model.PROpen, sha("b")), pr(2, model.PRMerged, sha("d"), sha("b"))}, last: []string{sha("a"), sha("b")}},
		"of two merged ones the later ended with it": {prs: []model.PR{x, pr(2, model.PRMerged, sha("d"), sha("b")), pr(3, model.PRMerged, sha("b"))}, last: []string{sha("a")}},
	} {
		t.Run(name, func(t *testing.T) {
			id := bson.NewObjectID()
			heads, err := Commits{Storage: openRecords{{TaskID: id, TaskKey: "DEMO-1", PRs: tc.prs}}}.OpenHeads(t.Context(), []bson.ObjectID{id})
			require.NoError(t, err)
			want := map[string][]string{}
			if tc.now != nil {
				want[sha("b")] = tc.now
			}
			assert.Equal(t, taskmodel.PullHeads{Last: tc.last, Replaced: want}, heads[id])
		})
	}
}
