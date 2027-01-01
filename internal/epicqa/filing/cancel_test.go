package filing_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/pkg/errx"
)

// replaced expects a Write that finds a newer commit, and returns the reason.
func (r *rig) replaced(rd *model.Round) string {
	r.reads(rd)
	r.reading(r.epic, r.child)
	r.merges(r.newerCommit(), r.child)
	r.epicIs(r.epic)
	return "a newer commit of the epic, " + newer + ", landed after the round, which is about " + sha
}

// A key whose look fails stays pending; the other one is cancelled all the same.
func TestFile_AFailedLookupStopsNoOther(t *testing.T) {
	r := newRig(t)
	first, second := finding(model.KindDefect, "empty-list"), finding(model.KindDefect, "no-title")
	rd := r.round(model.StateFound, first, second)
	why, down := r.replaced(rd), errors.New("no answer")
	r.tasks.EXPECT().FindByFinding(mock.Anything, first.Key).Return(nil, down).Once()
	r.absent(second.Key)
	r.settles(rd, second.Key, cancelled(why))

	r.reads(rd)
	_, err := r.filer.Write(t.Context(), rd.ID)
	require.ErrorIs(t, err, down)
}

// A write that fails every time ends with the next build: the key is cancelled.
func TestFile_AFailingWriteEndsWithItsBuild(t *testing.T) {
	r := newRig(t)
	defect := finding(model.KindDefect, "empty-list")
	rd := r.round(model.StateFound, defect)
	taken := errx.Conflict("the number is taken")
	r.reads(rd)
	r.unchanged(r.child)
	r.tasks.EXPECT().Create(mock.Anything, r.defectInput(rd, &defect)).Return(nil, taken).Once()
	r.absent(defect.Key)
	r.reads(rd)
	_, err := r.filer.Write(t.Context(), rd.ID)
	require.ErrorIs(t, err, taken)

	why := r.replaced(rd)
	r.absent(defect.Key)
	r.settles(rd, defect.Key, cancelled(why))
	r.reads(moved(rd, defect.Key))
	step, err := r.filer.Write(t.Context(), rd.ID)
	require.NoError(t, err)
	assert.Zero(t, step.Pending)
}
