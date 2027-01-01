//go:build integration

package storage_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	releasemodel "iamhero.dev/internal/release/model"
)

// A deploy that worked and left the macOS runner to a person wakes nobody; a failed one does.
func TestWake_TheMacosRunnerThatIsDueIsNoFailure(t *testing.T) {
	r := newHand(t)
	r.pullsHeads()
	sha := strings.Repeat("a", 40)
	for name, conclusion := range map[string]string{releasemodel.StepMacosRunner: "action_required", releasemodel.StepDeploy: "failure"} {
		r.insert("release_steps", &releasemodel.Step{TenantID: r.tenant, ProjectID: r.project, SHA: sha, Name: name, Failed: true, Conclusion: conclusion, At: r.now, SeenAt: r.now})
	}
	events := r.pullsAll(r.now.Add(-time.Minute), r.now.Add(time.Minute))
	if assert.Len(t, events, 1) {
		assert.Equal(t, releasemodel.StepDeploy, events[0].Detail)
	}
}
