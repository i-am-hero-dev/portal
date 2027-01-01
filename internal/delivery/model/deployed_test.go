package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// Deployed not read: every merge waits. Read, also as none: a merge in a repo that is not
// deployed waits for nothing, and the time is the app's release.
func TestDelivery_MergesLiveByDeployed(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	d := &Delivery{
		PRs:     []PR{{Repo: "acme/app", Number: 1, State: PRMerged, MergeSHA: "a1"}, {Repo: "acme/lib", Number: 2, State: PRMerged, MergeSHA: "b2"}},
		Commits: []Commit{{Repo: "acme/app", SHA: "a1", OnDefault: true, ReleasedAt: at}, {Repo: "acme/lib", SHA: "b2", OnDefault: true}},
	}
	_, live := d.MergesLive()
	assert.False(t, live, "not read")
	d.SetDeployed(nil)
	since, live := d.MergesLive()
	assert.True(t, live, "read: none of the repos left is deployed")
	assert.Equal(t, at, since)
	d.SetDeployed([]string{"acme/lib"})
	_, live = d.MergesLive()
	assert.False(t, live, "the library is deployed after all")
}
