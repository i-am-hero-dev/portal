package handlers_test

import (
	"context"
	"slices"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
)

// expectChecks adds what the workflow's check of a run writes to the store of
// runEnv. No task here is stopped. That each write holds only once is tested in
// the storage.
func expectChecks() *mocks.RunStorage {
	m, s := lastMem, lastRuns.(*mocks.RunStorage)
	e := s.EXPECT()
	ofAlice := mock.MatchedBy(func(r *model.Run) bool { return r.TenantID == "alice" && m.has(r.ID) })
	e.ReconcileHostedStop(anything, ofAlice).Return(nil, nil).Maybe()
	e.ExpireKeeper(anything, ofAlice, anything).RunAndReturn(func(_ context.Context, seen *model.Run, now time.Time) (bool, error) {
		set := bson.D{{Key: "state", Value: model.RunOffline}, {Key: "leaseEpoch", Value: seen.LeaseEpoch + 1}, {Key: "reason", Value: "runner offline"}, {Key: "updatedAt", Value: now}}
		if seen.SessionID != "" && seen.KeeperIssue == "" {
			set = append(set, bson.E{Key: "keeperIssue", Value: model.KeeperExpired})
		}
		if seen.KeeperIssue == "" {
			set = append(set, bson.E{Key: model.LostAtField, Value: now})
		}
		return m.setWhen(seen.TenantID, seen.ID, set, func(r *model.Run) bool {
			return r.Live && slices.Contains([]string{model.RunRunning, model.RunPreparing, model.RunWaiting}, r.State) &&
				sameMachine(r, seen) && r.LeaseEpoch == seen.LeaseEpoch && r.KeeperSession &&
				r.LastBeatAt != nil && !r.LastBeatAt.After(now.Add(-model.ReadoptionTimeout))
		}), nil
	}).Maybe()
	e.SetIfOffline(anything, ofAlice, anything).RunAndReturn(func(_ context.Context, seen *model.Run, set bson.D) (bool, error) {
		return m.setWhen(seen.TenantID, seen.ID, withLive(set), func(r *model.Run) bool {
			return r.Live && r.State == model.RunOffline && r.LeaseEpoch == seen.LeaseEpoch
		}), nil
	}).Maybe()
	return s
}

func sameMachine(a, b *model.Run) bool {
	return a.RunnerID != nil && b.RunnerID != nil && *a.RunnerID == *b.RunnerID
}

func (m *memRuns) has(id bson.ObjectID) bool {
	return len(m.which(func(r *model.Run) bool { return r.ID == id })) == 1
}

// taskOpen says that the task of the run is open, as the check before a write
// outside the hub reads it.
func taskOpen(id bson.ObjectID) {
	lastRuns.(*mocks.RunStorage).EXPECT().HostedStopDue(anything, mock.MatchedBy(func(r *model.Run) bool { return r.ID == id })).Return(false, nil).Maybe()
}
