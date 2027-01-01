package tasks

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/secscan/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// The task is made also without a tier from the scan; a retry never seeds twice, and the
// prediction of a reader that came in between stays.
func TestFile_TheTierOfTheTask(t *testing.T) {
	f := found("exec", "a.go")
	w := newWorld(f)
	w.noTier = true
	_, failed, err := w.filer(zap.NewNop()).FileWaiting(t.Context())
	require.NoError(t, err)
	assert.Zero(t, failed)
	assert.Empty(t, w.seeded)
	require.NotEmpty(t, w.linked[f.ID])

	seeded := &taskmodel.Task{Key: "DEMO-5", Tier: &tasktier.Values{History: []tasktier.Change{{Reason: tasktier.SeedReason}}}}
	read := &taskmodel.Task{Key: "DEMO-6", Tier: &tasktier.Values{Predicted: "docs", PredictedByReader: true}}
	w = newWorld()
	for _, tk := range []*taskmodel.Task{seeded, read} {
		require.NoError(t, w.filer(zap.NewNop()).seed(t.Context(), &model.Finding{}, tk))
	}
	assert.Empty(t, w.seeded)
	assert.Equal(t, "docs", read.Tier.Predicted)
}

// A tier that could not be written keeps the finding waiting; the next sweep finds the
// task and writes it, with no second task.
func TestFile_ATierThatFailsIsWrittenNextTime(t *testing.T) {
	f := found("exec", "a.go")
	w := newWorld(f)
	w.tierErr = errors.New("the database is away")
	_, failed, err := w.filer(zap.NewNop()).FileWaiting(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, failed)
	assert.Empty(t, w.linked)
	w.tierErr = nil
	_, _, err = w.filer(zap.NewNop()).FileWaiting(t.Context())
	require.NoError(t, err)
	assert.Len(t, w.tasks, 1)
	assert.Equal(t, []string{"DEMO-1"}, w.seeded)
	assert.Equal(t, "DEMO-1", w.linked[f.ID])
}

// The set changes between the question and the write: the finding waits, and the next sweep
// asks again.
func TestFile_TheTierGoesWhileItIsWritten(t *testing.T) {
	f := found("exec", "a.go")
	w := newWorld(f)
	w.lostTier = true
	_, failed, err := w.filer(zap.NewNop()).FileWaiting(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, failed)
	assert.Empty(t, w.linked)
	_, failed, err = w.filer(zap.NewNop()).FileWaiting(t.Context())
	require.NoError(t, err)
	assert.Zero(t, failed)
	assert.Equal(t, "DEMO-1", w.linked[f.ID])
}
