package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
)

// A result with a finding asks for the mark right away. A mark that fails does not fail the
// answer to the walker: the round owes it, and the filing marks.
func TestFinish_AFindingMarksTheEpic(t *testing.T) {
	for _, tc := range []struct {
		name  string
		found model.Finding
		fail  error
		marks bool
	}{
		{"a defect", found(model.KindDefect, "owner", "S1", "empty-title-accepted"), nil, true},
		{"a mark that fails", found(model.KindDefect, "owner", "S1", "empty-title-accepted"), errors.New("down"), true},
		{"an idea blocks nothing", found(model.KindBeyond, "member", "description", "export"), nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDesk(t)
			r := d.walking()
			var marked []bson.ObjectID
			d.results.Mark = func(_ context.Context, of *model.Round) error {
				marked = append(marked, of.ID)
				return tc.fail
			}
			d.reads(r)
			d.ends(r, nil)

			require.NoError(t, d.results.Finish(d.ctx, r.RunID, walk(first, tc.found)))

			assert.Equal(t, tc.marks, len(marked) == 1 && marked[0] == r.ID)
		})
	}
}
