package handlers_test

import (
	"context"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/tenant"
)

// The matchers of the session mocks: a call for another tenant, run, machine,
// lease or place in the history is an unexpected call.

func forAlice() any {
	return mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "alice" })
}

// underLease wants the epoch that the request was sent with in the context.
func (m *sessionMocks) underLease() any {
	return mock.MatchedBy(func(ctx context.Context) bool {
		epoch, ok := proto.LeaseEpoch(ctx)
		return ok && epoch == m.epoch
	})
}

func (m *sessionMocks) theRun() any {
	return mock.MatchedBy(func(r *model.Run) bool { return r.TenantID == "alice" && r.ID == m.runID })
}

func (m *sessionMocks) theMachine() any {
	return mock.MatchedBy(func(id bson.ObjectID) bool { return id == m.machineID })
}

// theAfter is the place in the history that the page asked to go on from.
func (m *sessionMocks) theAfter() any {
	return mock.MatchedBy(func(after *int64) bool {
		if after == nil || m.after == nil {
			return after == nil && m.after == nil
		}
		return *after == *m.after
	})
}
