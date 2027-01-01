package repofile_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
)

func TestSync_LooksForTheTaskAfterSaving(t *testing.T) {
	broken := errors.New("mongo is away")
	for name, tc := range map[string]struct {
		look    error
		dropped bool
	}{
		"deleted meanwhile": {task.ErrTaskNotFound, true},
		"look failed":       {broken, false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, link("a.md"))
			w.tasks.EXPECT().FindByID(mock.Anything, w.tk.ID).Return(w.tk, nil).Once()
			again := w.tasks.EXPECT().FindByID(mock.Anything, w.tk.ID).Return(nil, tc.look).Once()
			w.serves(map[string]string{"a.md": "x"}).Once()
			_, save := w.saved()
			save.Once()
			again.NotBefore(save.Call)
			w.nothingStored(1)
			keeps := 1
			if tc.dropped {
				keeps = 2
			}
			kept := w.keeps(keeps)
			err := w.a.Sync(context.Background(), w.in)
			if tc.dropped {
				require.NoError(t, err)
				assert.Nil(t, (*kept)[1], "every file of the task goes")
				return
			}
			require.ErrorIs(t, err, broken, "it is tried again")
		})
	}
}
