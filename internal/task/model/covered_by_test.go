package model

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func covered(c ...CoveredBy) *Report {
	return &Report{State: ReportReadyForReview, NoCode: true, Summary: "s", CoveredBy: c}
}

func TestReport_CoveredBy(t *testing.T) {
	t.Parallel()
	r := covered(CoveredBy{TaskKey: " DEMO-2 ", What: " the import ", Evidence: " commit a1b2c3d "}, CoveredBy{TaskKey: "DEMO-3", What: "the export", Evidence: "  "})
	require.NoError(t, r.Normalize())
	raw, err := bson.Marshal(r)
	require.NoError(t, err)
	var stored Report
	require.NoError(t, bson.Unmarshal(raw, &stored))
	assert.Equal(t, []CoveredBy{{TaskKey: "DEMO-2", What: "the import", Evidence: "commit a1b2c3d"}, {TaskKey: "DEMO-3", What: "the export"}}, stored.CoveredBy)
	assert.Contains(t, r.Markdown(), "\nCovered by:\n- DEMO-2: the import; evidence: commit a1b2c3d\n- DEMO-3: the export\n")
}

func TestReport_CoveredByRefused(t *testing.T) {
	t.Parallel()
	good := CoveredBy{TaskKey: "DEMO-2", What: "the import"}
	full := strings.Repeat("ї", maxReportItemLen)
	for name, change := range map[string]func(*Report){
		"working":           func(r *Report) { r.State = ReportWorking },
		"no state":          func(r *Report) { r.State = "" },
		"blocked":           func(r *Report) { r.State = ReportBlocked },
		"with code":         func(r *Report) { r.NoCode = false },
		"no key":            func(r *Report) { r.CoveredBy[1].TaskKey = " " },
		"blank what":        func(r *Report) { r.CoveredBy[1].What = " \n" },
		"what too long":     func(r *Report) { r.CoveredBy[1].What = full + "x" },
		"evidence too long": func(r *Report) { r.CoveredBy[1].Evidence = full + "x" },
		"at most 20":        func(r *Report) { r.CoveredBy = slices.Repeat([]CoveredBy{good}, 21) },
	} {
		r := covered(good, good)
		change(r)
		err := r.Normalize()
		require.ErrorContains(t, err, "covered_by", name)
		assert.Equal(t, name == "at most 20", strings.Contains(err.Error(), "at most 20 "), err)
	}
	require.NoError(t, covered(slices.Repeat([]CoveredBy{good}, 20)...).Normalize())
	require.NoError(t, covered(good, CoveredBy{TaskKey: "DEMO-2", What: full, Evidence: full}).Normalize(), "at the limit, and one task twice")
}

func TestReport_WithoutCoveredBy(t *testing.T) {
	t.Parallel()
	raw, err := bson.Marshal(bson.M{"state": "ready_for_review", "summary": "older", "done": bson.A{"x"}})
	require.NoError(t, err)
	var r Report
	require.NoError(t, bson.Unmarshal(raw, &r))
	assert.Nil(t, r.CoveredBy)
	assert.NotContains(t, r.Markdown(), "Covered")
	r = Report{Summary: "s", CoveredBy: []CoveredBy{}}
	require.NoError(t, r.Normalize(), "an empty list says nothing")
	raw, err = bson.Marshal(&r)
	require.NoError(t, err)
	assert.False(t, strings.Contains(string(raw), "coveredBy"))
}
