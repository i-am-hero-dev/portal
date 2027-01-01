package filing_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/filing"
	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// What exists is linked before anything is cancelled, also when it comes later in the round.
func TestFile_LinksBeforeItCancels(t *testing.T) {
	missing, there := finding(model.KindDefect, "empty-list"), finding(model.KindDefect, "no-title")
	t.Run("replaced build", func(t *testing.T) {
		r := newRig(t)
		rd := r.round(model.StateFound, missing, there)
		sub := r.subtask(there.Key, taskmodel.StatusTodo, 0)
		why := r.replaced(rd)
		r.absent(missing.Key)
		r.found(there.Key, sub)
		linked := r.settles(rd, there.Key, toTask(sub))
		r.settles(rd, missing.Key, cancelled(why)).NotBefore(linked)
		r.reads(moved(rd, missing.Key, there.Key))

		_, err := r.filer.Write(t.Context(), rd.ID)
		require.NoError(t, err)
	})
	t.Run("never case", func(t *testing.T) {
		r := newRig(t)
		rd := r.round(model.StateFound, missing, there)
		sub := r.subtask(there.Key, taskmodel.StatusTodo, 0)
		r.epic.DeletedAt = &r.now
		r.linkStarts(rd)
		r.absent(missing.Key)
		r.found(there.Key, sub)
		linked := r.settles(rd, there.Key, toTask(sub))
		r.settles(rd, missing.Key, cancelled(filing.ReasonEpicDeleted)).NotBefore(linked)
		r.reads(moved(rd, missing.Key, there.Key))

		_, err := r.filer.Link(t.Context(), rd.ID)
		require.NoError(t, err)
	})
}
