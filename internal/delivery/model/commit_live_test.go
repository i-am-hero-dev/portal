package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestDelivery_CommitLive(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	d := &Delivery{
		Commits: []Commit{
			{SHA: "aaaaaaaa11", OnDefault: true, At: at},
			{SHA: "bbbbbbbb22", OnDefault: true, At: at.Add(2 * time.Hour)},
			{SHA: "cccccccc33", At: at},
		},
		PRs: []PR{{HeadSHA: "dddddddd44", MergeSHA: "aaaaaaaa11"}, {HeadSHA: "eeeeeeee55"}},
		Deploys: []Deploy{
			{Env: "staging", At: at.Add(3 * time.Hour)},
			{Env: EnvProduction, At: at.Add(time.Hour)},
		},
	}
	for sha, want := range map[string][2]bool{
		"aaaaaaaa":   {true, true},
		"bbbbbbbb22": {false, true}, // merged after the deploy
		"cccccccc":   {false, true}, // only on a branch
		"dddddddd":   {true, true},  // the head of a merged pull request
		"eeeeeeee":   {false, true}, // the head of an open one
		"ffffffff":   {false, false},
		"":           {false, false},
	} {
		live, known := d.CommitLive(sha)
		assert.Equal(t, want, [2]bool{live, known}, sha)
	}
	live, known := (*Delivery)(nil).CommitLive("aaaaaaaa")
	assert.False(t, live || known)
}
