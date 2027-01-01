package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
)

// GitHub said that the pull request was merged, the event that names the merge
// commit is missing: an ok on its branch is not an ok on the line.
func TestAddPulls_AMergeWithoutItsCommitIsNotOnTheLine(t *testing.T) {
	project := bson.NewObjectID()
	recs := []deliverymodel.Delivery{{ProjectID: project, TaskKey: "DEMO-1", PRs: []deliverymodel.PR{
		{Repo: "acme/app", Number: 3, State: deliverymodel.PRMerged, HeadSHA: "b", OldHeads: []string{"a"}},
	}}}
	f := &release.Facts{Line: &model.Line{ProjectID: project, Repo: "acme/app", Commits: []model.Commit{{SHA: "c", Title: "fix: other"}}}}
	addPulls(f, recs)
	assert.Empty(t, f.Merges)
	assert.Equal(t, []release.Unmerged{{TaskKey: "DEMO-1", Commits: []string{"a", "b"}}}, f.Unmerged)

	f = &release.Facts{Line: &model.Line{ProjectID: project, Repo: "acme/app", Commits: []model.Commit{{SHA: "c", Title: "fix: it (#3)"}}}}
	addPulls(f, recs)
	assert.Empty(t, f.Unmerged, "a commit on the line says that it merged it")
}
