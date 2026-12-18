package demo

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/demomode"
)

// seeded builds the whole sample content in memory.
func seeded() *builder {
	b := newBuilder(time.Date(2026, 12, 1, 10, 17, 0, 0, time.UTC), demomode.UserID)
	b.addWebsite()
	b.addHome()
	b.addLife()
	b.addInbox()
	return b
}

func TestSeed_HasEnoughToShowWhatIamheroDoes(t *testing.T) {
	b := seeded()
	assert.Len(t, b.projects, 3)
	assert.GreaterOrEqual(t, len(b.tasks), 15)
	assert.GreaterOrEqual(t, len(b.thoughts), 5, "an inbox with items")

	statuses := map[string]int{}
	var deferred, due, subtasks, withTags int
	for _, d := range b.tasks {
		tk := d.(*taskmodel.Task)
		statuses[tk.Status]++
		if tk.DeferUntil != nil {
			deferred++
		}
		if tk.DueAt != nil {
			due++
		}
		if tk.ParentTaskID != nil {
			subtasks++
		}
		if len(tk.Tags) > 0 {
			withTags++
		}
		assert.Equal(t, demomode.UserID, tk.TenantID)
	}
	for _, s := range []string{"todo", "in_progress", "review", "done", "someday", "cancelled"} {
		assert.Positive(t, statuses[s], "a task in status %s", s)
	}
	assert.Positive(t, deferred, "a deferred task")
	assert.Positive(t, due, "a task with a due date")
	assert.Positive(t, subtasks, "subtasks")
	assert.Positive(t, withTags, "tags and contexts")
}

func TestSeed_KeysAreUniquePerProjectAndSubtasksPointAtParents(t *testing.T) {
	b := seeded()
	proj := map[bson.ObjectID]*projectmodel.Project{}
	for _, d := range b.projects {
		p := d.(*projectmodel.Project)
		proj[p.ID] = p
		assert.Regexp(t, `^[A-Z]{2,10}$`, p.Key)
	}
	keys := map[string]bool{}
	ids := map[bson.ObjectID]*taskmodel.Task{}
	for _, d := range b.tasks {
		tk := d.(*taskmodel.Task)
		require.False(t, keys[tk.Key], "duplicate key %s", tk.Key)
		keys[tk.Key] = true
		ids[tk.ID] = tk
		assert.True(t, strings.HasPrefix(tk.Key, proj[tk.ProjectID].Key+"-"), tk.Key)
	}
	for _, tk := range ids {
		if tk.ParentTaskID != nil {
			parent, ok := ids[*tk.ParentTaskID]
			require.True(t, ok, "%s has a parent that exists", tk.Key)
			assert.Equal(t, parent.ProjectID, tk.ProjectID)
		}
		for _, dep := range tk.DependsOn {
			assert.Contains(t, ids, dep)
		}
	}
}

// TestSeed_ScenarioTaskPassesTheAppsOwnValidation: the showcase is built from
// the same rules the app enforces on real input, so it cannot drift into a
// state the UI could never produce.
func TestSeed_ScenarioTaskPassesTheAppsOwnValidation(t *testing.T) {
	b := seeded()
	var tk *taskmodel.Task
	for _, d := range b.tasks {
		if c := d.(*taskmodel.Task); len(c.Scenarios) > 0 {
			tk = c
		}
	}
	require.NotNil(t, tk, "one task has scenarios")

	for _, s := range tk.Scenarios {
		p, err := taskmodel.ParseScenario(s.Text)
		require.NoError(t, err, s.ID)
		assert.Equal(t, s.Tag, p.Tag, s.ID)
	}
	prod, ok := taskmodel.ParseProdSpec(tk.Scenarios[3].Text)
	require.True(t, ok, "the @prod scenario has a URL and an expectation")
	assert.Equal(t, "https://example.com/", prod.URL)
	require.Len(t, tk.ProdChecks, 1)
	assert.Equal(t, "S4", tk.ProdChecks[0].ScenarioID)
	assert.Len(t, tk.ProdChecks[0].History, 6)

	require.NoError(t, taskmodel.CheckScenarioResults(append([]taskmodel.ScenarioResult(nil), tk.LastAnswers...), tk.Scenarios))

	sc := taskmodel.ScoreAnswers(tk.Scenarios, tk.LastAnswers, tk.Verdicts...)
	require.NotNil(t, sc, "there is a scorecard")
	assert.Equal(t, 5, sc.Total)
	assert.Equal(t, 1, sc.Rejected, "the owner rejected one scenario")
	assert.Positive(t, sc.Shown)
	assert.Equal(t, []string{"S5"}, sc.Mismatch, "reasoning with high confidence, not judged, is flagged")

	var report, review, plain int
	for _, c := range b.comments {
		cm := c.(*taskmodel.Comment)
		if cm.TaskID != tk.ID {
			continue
		}
		switch {
		case cm.Report != nil:
			report++
			require.NoError(t, cm.Report.Normalize())
		case cm.Review != nil:
			review++
			require.NoError(t, cm.Review.Normalize())
		default:
			plain++
		}
		assert.True(t, taskmodel.IsValidCommentType(cm.Type) || cm.Type == "")
	}
	assert.Equal(t, 1, report, "a report card")
	assert.Equal(t, 1, review)
	assert.Positive(t, plain, "plain comments")
}
