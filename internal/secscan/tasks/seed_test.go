package tasks

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

// A refused write links the finding only when what is stored says that no seed is due.
func TestFile_TheSeedIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		meanwhile *tasktier.Values
		linked    bool
	}{
		"the reader wrote": {meanwhile: &tasktier.Values{Predicted: "docs", PredictedByReader: true}, linked: true},
		"the owner set":    {meanwhile: &tasktier.Values{Owner: "docs"}, linked: true},
		"another seeded":   {meanwhile: &tasktier.Values{History: []tasktier.Change{{Reason: tasktier.SeedReason}}}, linked: true},
		"a newer run":      {meanwhile: &tasktier.Values{StartedGen: "g9"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := found("exec", "a.go")
			w := newWorld(f)
			w.refuse = true
			w.beforeSeed = func(tk *taskmodel.Task) { tk.Tier = c.meanwhile }
			_, failed, err := w.filer(zap.NewNop()).FileWaiting(t.Context())
			require.NoError(t, err)
			assert.Equal(t, c.linked, failed == 0)
			assert.Equal(t, c.linked, w.linked[f.ID] != "")
			assert.Empty(t, w.seeded)
			if !c.linked {
				w.refuse, w.beforeSeed = false, nil
				for range 2 {
					_, failed, err = w.filer(zap.NewNop()).FileWaiting(t.Context())
					require.NoError(t, err)
					assert.Zero(t, failed)
				}
				assert.Equal(t, []string{"DEMO-1"}, w.seeded, "once")
				assert.Equal(t, "DEMO-1", w.linked[f.ID])
			}
		})
	}
}

// The seed was stored and the answer lost: the next sweep finds it and writes nothing.
func TestFile_TheSeedAnswerIsLost(t *testing.T) {
	f := found("exec", "a.go")
	w := newWorld(f)
	w.lostAnswer = true
	_, failed, err := w.filer(zap.NewNop()).FileWaiting(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, failed)
	assert.Empty(t, w.linked)
	_, failed, err = w.filer(zap.NewNop()).FileWaiting(t.Context())
	require.NoError(t, err)
	assert.Zero(t, failed)
	assert.Equal(t, []string{"DEMO-1"}, w.seeded)
	assert.Equal(t, "DEMO-1", w.linked[f.ID])
}

// A deleted task takes no seed; its finding does not wait for ever.
func TestFile_TheSeedIsNotNeeded(t *testing.T) {
	now := utc.Now()
	for name, tk := range map[string]*taskmodel.Task{
		"deleted":   {DeletedAt: &now},
		"the owner": {Tier: &tasktier.Values{Owner: "docs"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld()
			require.NoError(t, w.filer(zap.NewNop()).seed(t.Context(), nil, tk))
			assert.Empty(t, w.seeded)
		})
	}
}
