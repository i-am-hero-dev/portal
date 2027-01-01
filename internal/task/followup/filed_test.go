package followup

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func fileVerdict(t *testing.T, m *mem, src *model.Task, verdict string, points ...model.ReviewPoint) string {
	t.Helper()
	key, err := New(m, m, free{}, "https://hub.test/").FileVerdict(context.Background(), src, verdict, "a1b2c3d4", points)
	require.NoError(t, err)
	return key
}

func claimed(t *model.Task) {
	t.Claim = &model.Claim{ActorID: "s", ExpiresAt: utc.Now().Add(time.Hour)}
}

// The collector was closed before the retry, and the retry has one finding more.
func TestFileVerdict_OnlyTheNewFinding(t *testing.T) {
	m, src := &mem{}, reviewed()
	assert.Equal(t, "DEMO-5", fileVerdict(t, m, src, "run1", typo))
	m.tasks[0].Status = model.StatusDone
	before := *m.tasks[0]
	assert.Equal(t, "DEMO-6", fileVerdict(t, m, src, "run1", typo, noTest))
	assert.Equal(t, before, *m.tasks[0])
	assert.NotContains(t, m.tasks[1].Description, "a typo")
	assert.Contains(t, m.tasks[1].Description, "no test")

	claimed(m.tasks[1])
	assert.Equal(t, "DEMO-6", fileVerdict(t, m, src, "run1", typo, noTest), "both are filed now")
	assert.Len(t, m.tasks, 2)
}

// The collector had the finding from another verdict: its text stays as it is, and it
// remembers this verdict too.
func TestFileVerdict_AFindingAnotherVerdictFiled(t *testing.T) {
	m, src := &mem{}, reviewed()
	file(t, m, src, typo) // by a review without an identity, or before it was kept
	text := m.tasks[0].Description
	assert.Equal(t, "DEMO-5", fileVerdict(t, m, src, "run1", typo))
	assert.Equal(t, "DEMO-5", fileVerdict(t, m, src, "run2", typo, typo))
	assert.Equal(t, text, m.tasks[0].Description)
	claimed(m.tasks[0])
	for _, run := range []string{"run1", "run2"} {
		assert.Equal(t, "DEMO-5", fileVerdict(t, m, src, run, typo))
	}
	assert.Len(t, m.tasks, 1)
}

// The same words in another verdict after the collector was closed: the finding came back.
func TestFileVerdict_AnotherVerdictIsFiled(t *testing.T) {
	m, src := &mem{}, reviewed()
	fileVerdict(t, m, src, "run1", typo)
	m.tasks[0].Status = model.StatusDone
	assert.Equal(t, "DEMO-6", fileVerdict(t, m, src, "run10", typo))
	assert.Equal(t, 1, strings.Count(m.tasks[1].Description, "a typo"))
}

func TestFileVerdict_AFailedSearchFilesNothing(t *testing.T) {
	m := &mem{find: errors.New("down")}
	_, err := New(m, m, free{}, "https://hub.test").FileVerdict(context.Background(), reviewed(), "run1", "", []model.ReviewPoint{typo})
	require.ErrorContains(t, err, "down")
	assert.Empty(t, m.tasks)
}
