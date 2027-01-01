package rulescheck_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/rulescheck"
	"iamhero.dev/internal/rulescheck/mocks"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
)

// A waiting request claims nothing once the machine lost its access, its switch or the repo.
func TestService_Lease_EligibilityIsReadAgain(t *testing.T) {
	holding := model.Status{TestJobs: true, Checkouts: []model.Checkout{{Repo: "acme/shop"}}}
	for name, c := range map[string]struct {
		now  model.Status
		err  error
		want error
	}{
		"token revoked or owner gone": {err: runner.ErrInvalidToken, want: runner.ErrInvalidToken},
		"test jobs off":               {now: model.Status{Checkouts: holding.Checkouts}, want: rulescheck.ErrNoJob},
		"checkout removed":            {now: model.Status{TestJobs: true}, want: rulescheck.ErrNoJob},
	} {
		t.Run(name, func(t *testing.T) {
			jobs := mocks.NewQueue(t) // one look, made before the change
			jobs.EXPECT().Take(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, rulescheck.ErrNoJob).Once()
			s := &rulescheck.Service{Jobs: jobs, Every: time.Millisecond}
			_, err := s.Lease(t.Context(), &model.Runner{Status: holding}, time.Minute,
				func(context.Context) (*model.Runner, error) { return &model.Runner{Status: c.now}, c.err })
			assert.ErrorIs(t, err, c.want)
		})
	}
}
