package service

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan/model"
	walmodel "iamhero.dev/internal/wal/model"
)

const page = "https://example.com/projects/1"

func TestReport_Text(t *testing.T) {
	id := bson.NewObjectID()
	at := time.Date(2026, 1, 2, 3, 4, 5, 678_912_345, time.UTC)
	r := report(id, &model.Result{StartedAt: at, Repos: 2, Commits: 5, Found: 3}, page)
	assert.Equal(t, "Security scan: complete, findings: 3", r.Title)
	assert.Equal(t, "The scan with fixed rules was complete.\n\n- repos: 2, not read in full: 0\n- commits read: 5\n- findings: 3\n\n[Project page]("+page+")", r.Body)
	assert.Equal(t, r.Key, report(id, &model.Result{StartedAt: at.Truncate(time.Millisecond)}, page).Key, "as MongoDB gives it back")
	assert.NotEqual(t, r.Key, report(id, &model.Result{StartedAt: at.Add(time.Millisecond)}, page).Key)
	assert.NotEqual(t, r.Key, report(bson.NewObjectID(), &model.Result{StartedAt: at}, page).Key)

	r = report(id, &model.Result{StartedAt: at, Repos: 2, Problems: []model.Problem{{Repo: "acme/site", Why: "too large", Passed: true}},
		Read: &model.ReadResult{Problems: []model.Problem{{Repo: "acme/shop", Why: "by a model"}}}}, page)
	assert.Equal(t, "Security scan: not complete, findings: 0", r.Title)
	assert.Contains(t, r.Body, "was not complete.\n\n- repos: 2, not read in full: 1\n")
	assert.Contains(t, r.Body, "\n\nNot read in full:\n- acme/site: too large\n\n[Project page]")
	assert.NotContains(t, r.Body, "acme/shop", "the reading by a model is not reported here")
}

func TestReport_TextAsLongAsAnEntryHolds(t *testing.T) {
	const head, tail = "h", "t"
	problems := func(n int) (out []model.Problem) {
		for i := range n {
			out = append(out, model.Problem{Repo: fmt.Sprintf("acme/r%04d", i), Why: strings.Repeat("é", 85)}) // a line of 100
		}
		return out
	}
	fixed := utf8.RuneCountInString(head + "\n\nNot read in full:" + tail)
	exact := problems(walmodel.MaxBody / 100)
	exact[0].Why = strings.Repeat("é", 85-fixed)
	got := body(head, exact, tail)
	require.Equal(t, walmodel.MaxBody, utf8.RuneCountInString(got))
	assert.NotContains(t, got, "more, see")
	assert.Equal(t, len(exact), strings.Count(got, "\n- "))

	for name, all := range map[string][]model.Problem{
		"one character more": append([]model.Problem{{Repo: "acme/r", Why: exact[0].Why + "ééééé"}}, exact[1:]...),
		"one line more":      append(problems(1), exact...),
		"many":               problems(1200),
	} {
		got = body(head, all, tail)
		assert.LessOrEqual(t, utf8.RuneCountInString(got), walmodel.MaxBody, name)
		assert.Greater(t, utf8.RuneCountInString(got), walmodel.MaxBody-200, name+": no line is left out without need")
		lines := strings.Split(strings.TrimSuffix(got, tail), "\n- ")[1:]
		listed := lines[:len(lines)-1]
		for i, l := range listed {
			assert.Equal(t, all[i].Repo+": "+all[i].Why, l, name)
		}
		assert.Equal(t, fmt.Sprintf("and %d more, see the project page", len(all)-len(listed)), lines[len(lines)-1], name)
	}
}
