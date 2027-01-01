package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestLastLandedAndOwnWork(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2026, 12, 1, 10, m, 0, 0, time.UTC) }
	one := Delivery{
		Commits: []Commit{
			{Repo: "acme/shop", SHA: "e1", OnDefault: true, At: at(5)},
			{Repo: "acme/shop", SHA: "e2", OnDefault: true, At: at(1), LandedAt: at(7)},
			{Repo: "acme/shop", SHA: "e3", At: at(20)},
			{Repo: "acme/shop", SHA: "e4", OnDefault: true, Mention: true, At: at(21)},
			{Repo: "acme/site", SHA: "e5", OnDefault: true, At: at(22)},
		},
		PRs: []PR{{Repo: "acme/shop", Number: 7, State: PRMerged, MergeSHA: "e1", HeadSHA: "h1"}, {Repo: "acme/site", Number: 8, State: PRMerged, MergeSHA: "e5"}},
	}
	assert.Equal(t, "e2", LastLanded([]Delivery{{}, one}, "Acme/Shop"), "by when it came to the default branch")
	assert.Empty(t, LastLanded([]Delivery{one}, "acme/shop-2"))
	assert.Empty(t, LastLanded(nil, "acme/shop"))

	var shas []string
	for _, c := range one.OwnWork() {
		shas = append(shas, c.SHA)
	}
	assert.Equal(t, []string{"h1", "e2", ""}, shas, "the head for a merge, empty when it is not known")
	assert.Equal(t, "e1", one.Commits[0].SHA, "the record stays as it is")
}

func TestLastLanded_OneOfTwoAtTheSameTime(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	of := func(sha string) Delivery {
		return Delivery{Commits: []Commit{{Repo: "acme/shop", SHA: sha, OnDefault: true, At: at}}}
	}
	assert.Equal(t, LastLanded([]Delivery{of("e1"), of("e2")}, "acme/shop"), LastLanded([]Delivery{of("e2"), of("e1")}, "acme/shop"))
}
