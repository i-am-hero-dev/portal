package rulescheck_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/rulescheck"
	"iamhero.dev/internal/rulescheck/mocks"
	"iamhero.dev/internal/runner/model"
)

// A claim that cannot be confirmed is taken back and never handed out.
func TestService_Lease_TheGrantIsNotConfirmed(t *testing.T) {
	holding := model.Status{TestJobs: true, Checkouts: []model.Checkout{{Repo: "acme/shop"}}}
	down, stuck := errors.New("read failed"), errors.New("write failed")
	for name, c := range map[string]struct{ read, back, want error }{
		"the read fails":          {read: down, want: down},
		"the taking back fails":   {back: stuck, want: stuck},
		"the request is over too": {read: context.Canceled, want: context.Canceled},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			jobs := mocks.NewQueue(t)
			jobs.EXPECT().Take(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
				Return(&rulescheck.Job{Repo: "acme/shop"}, nil).Once()
			jobs.EXPECT().Untake(mock.MatchedBy(func(c context.Context) bool { return c.Err() == nil }), mock.Anything).Return(c.back).Once()
			s := &rulescheck.Service{Jobs: jobs, Every: time.Millisecond}
			j, err := s.Lease(ctx, &model.Runner{Status: holding}, time.Minute, func(context.Context) (*model.Runner, error) {
				cancel()
				return &model.Runner{}, c.read
			})
			assert.Nil(t, j)
			assert.ErrorIs(t, err, c.want)
		})
	}
}
