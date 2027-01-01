package model

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func usd(v float64) *float64 { return &v }

func TestReport_PreReads(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		reads []PreRead
		lines []string
	}{
		"not told": {nil, nil},
		"none":     {[]PreRead{}, []string{"none"}},
		"two": {[]PreRead{
			{Model: " Fable ", CostUSD: usd(1.2), Findings: PreReadFindings{Blocker: 1, Should: 2}, Fixed: 3, Classes: []string{" lost  update ", ""}},
			{Model: "Codex"},
		}, []string{"Fable, $1.20: 1 blocker, 2 should; fixed 3 of 3 (lost update)", "Codex, cost not known: nothing found"}},
		"free": {[]PreRead{{Model: "Local", CostUSD: usd(math.Copysign(0, -1)), Findings: PreReadFindings{Nit: 1}}}, []string{"Local, $0.00: 1 nit; fixed 0 of 1"}},
		"at the limit": {[]PreRead{{Model: "Big", CostUSD: usd(1000), Findings: PreReadFindings{Blocker: 1000, Should: 1000, Nit: 1000}, Fixed: 3000}},
			[]string{"Big, $1000.00: 1000 blocker, 1000 should, 1000 nit; fixed 3000 of 3000"}},
		"not free": {[]PreRead{{Model: "Small", CostUSD: usd(0.004)}}, []string{"Small, under $0.01: nothing found"}},
	} {
		r := &Report{Summary: "s", PreReads: c.reads}
		require.NoError(t, r.Normalize(), name)
		raw, err := bson.Marshal(r)
		require.NoError(t, err, name)
		var stored Report
		require.NoError(t, bson.Unmarshal(raw, &stored), name)
		assert.Equal(t, c.lines, stored.PreReadLines(), name)
		assert.Equal(t, r.PreReads, stored.PreReads, "%s: nil and [] stay apart in the database", name)
		assert.Equal(t, c.lines != nil, strings.Contains(r.Markdown(), "Pre-reads:\n- "+strings.Join(c.lines, "\n- ")+"\n"), name)
	}
}

func TestReport_PreReadsRefused(t *testing.T) {
	t.Parallel()
	for name, p := range map[string]PreRead{
		"model is required":     {Model: " "},
		"max 60 characters":     {Model: strings.Repeat("m", 61)},
		"cost_usd must be":      {Model: "m", CostUSD: usd(-1)},
		"leave it out":          {Model: "m", CostUSD: usd(math.NaN())},
		"0 to 1000; leave":      {Model: "m", CostUSD: usd(1000.5)},
		"each count":            {Model: "m", Findings: PreReadFindings{Should: -1}},
		"findings must be 0 to": {Model: "m", Findings: PreReadFindings{Blocker: 1001}},
		"fixed must be 0 to":    {Model: "m", Findings: PreReadFindings{Blocker: 1000, Should: 1}, Fixed: 1002},
		"to the number":         {Model: "m", Findings: PreReadFindings{Nit: 1}, Fixed: -1},
		"number of findings":    {Model: "m", Findings: PreReadFindings{Nit: 1}, Fixed: 2},
		"there are none":        {Model: "m", Classes: []string{"races"}},
		"at most 10 classes":    {Model: "m", Classes: make([]string, 11)},
		"longer than 60 chara":  {Model: "m", Classes: []string{strings.Repeat("c", 61)}},
	} {
		require.ErrorContains(t, (&Report{Summary: "s", PreReads: []PreRead{p}}).Normalize(), name)
	}
	require.ErrorContains(t, (&Report{Summary: "s", PreReads: make([]PreRead, 11)}).Normalize(), "at most 10 pre_reads")
}
