package holds_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
)

// A repo that the App cannot read proves nothing about the commit.
func TestSweep_NoAccessKeepsTheFindingPending(t *testing.T) {
	r, f := newRig(t), finding()
	r.lines.EXPECT().Get(mock.Anything, f.ProjectID).Return(line(), nil).Once()
	r.github.EXPECT().OpenScan(mock.Anything, "alice", f.ProjectID, "acme/shop").Return(nil, secscan.ErrNoAccess).Once()
	r.looked(f, model.HoldPending)
	assert.Zero(t, sweep(t, r, f))
}
