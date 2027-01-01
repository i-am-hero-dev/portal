package mcpserver

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
)

func TestCIViews(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	r := deliverymodel.CIResult{Check: "build", URL: "https://github.com/acme/app/runs/1", StartedAt: at, EndedAt: at.Add(7 * time.Minute), Base: "a", Tested: "m", Failed: "TestExport", Error: "want 2"}
	passed := r
	passed.Passed = true
	got := ciViews(&deliverymodel.Delivery{PRs: []deliverymodel.PR{
		{Repo: "acme/app", Number: 6, HeadSHA: "x"}, // no result yet
		{Repo: "acme/app", Number: 7, HeadSHA: "b", CI: &r},
		{Repo: "acme/app", Number: 8, HeadSHA: "c", State: deliverymodel.PRMerged, CI: &passed},
	}})
	want := CIView{
		Repo: "acme/app", Number: 7, Commit: "b", Base: "a", Tested: "m", Check: "build", State: "failed", Started: "2026-12-01T12:00:00Z", Seconds: 420,
		FailedTest: "TestExport", FailedError: "want 2", URL: "https://github.com/acme/app/runs/1",
	}
	other := want
	other.Number, other.Commit, other.State, other.FailedTest, other.FailedError = 8, "c", "passed", "", ""
	assert.Equal(t, []CIView{want, other}, got)
}
