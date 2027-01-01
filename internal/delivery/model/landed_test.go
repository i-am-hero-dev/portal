package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The commit that brought a pull request to the default branch stays however much is
// pushed later, and the deploy is waited for from when it came there.
func TestLandWith_TheCommitStays(t *testing.T) {
	merged := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	landed := merged.Add(72 * time.Hour)
	d := &Delivery{}
	d.AddCommit(&Commit{Repo: "acme/app", SHA: "first", At: merged})
	d.AddCommit(&Commit{Repo: "acme/app", SHA: "head", Prev: "first", At: merged})
	d.MergePR(&PR{Repo: "acme/app", Number: 1, State: PRMerged, Base: "hero/DEMO-2", HeadSHA: "head", MergeSHA: "part", At: merged})
	assert.Equal(t, merged.Add(Unmarked), d.MarkerDue())

	via := &Commit{Repo: "acme/app", SHA: "squash", OnDefault: true, At: merged, LandedAt: landed}
	require.True(t, d.LandWith("Acme/App", 1, via))
	assert.False(t, d.LandWith("acme/app", 1, via), "once")
	assert.False(t, d.LandWith("acme/app", 2, via), "no such pull request")
	assert.Equal(t, landed.Add(Unmarked), d.MarkerDue())

	d.SetDeploy(Deploy{Env: EnvProduction, SHA: "squash", At: landed}, map[string]bool{"squash": true})
	live, known := d.CommitLive("first")
	assert.True(t, live && known, "an earlier commit of the pull request")

	for i := range 2 * MaxCommits {
		d.AddCommit(&Commit{Repo: "acme/app", SHA: fmt.Sprintf("later%d", i), At: landed})
	}
	assert.NotNil(t, d.MergeCommit(d.FindPR("acme/app", 1)))
}
