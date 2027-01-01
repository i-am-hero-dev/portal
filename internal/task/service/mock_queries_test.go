package service

// mock_queries_test.go holds the query, stale, tag, claim and count stubs
// of mockStorage (split out of mock_test.go to keep files under 255 lines).

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

func (m *mockStorage) FindCompletedSince(_ context.Context, _ bson.ObjectID, _ time.Time) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockStorage) FindCreatedSince(_ context.Context, _ bson.ObjectID, _ time.Time) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockStorage) FindStaleByStatus(_ context.Context, _ bson.ObjectID, _ string, _ time.Time) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockStorage) MarkStale(_ context.Context, _ bson.ObjectID, _ time.Time, _ int) error {
	return nil
}

func (m *mockStorage) ClearStale(_ context.Context, _ bson.ObjectID) error {
	return nil
}

func (m *mockStorage) FindStaleByProject(_ context.Context, _ bson.ObjectID) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockStorage) SetTag(_ context.Context, _ bson.ObjectID, tag taskmodel.TagPair, _, _ string) error {
	m.setTags = append(m.setTags, tag)
	return nil
}

func (m *mockStorage) RemoveTag(_ context.Context, _ bson.ObjectID, tag taskmodel.TagPair, _, _ string) error {
	m.removedTags = append(m.removedTags, tag)
	return nil
}

func (m *mockStorage) FindWorkingSet(_ context.Context, _ time.Time) ([]*taskmodel.Task, error) {
	return nil, nil
}

func (m *mockStorage) CountSubtasks(ctx context.Context, ids []bson.ObjectID) (map[string]taskmodel.SubtaskCount, error) {
	if m.countSubtasksFn != nil {
		return m.countSubtasksFn(ctx, ids)
	}
	out := map[string]taskmodel.SubtaskCount{}
	for _, id := range ids {
		out[id.Hex()] = taskmodel.SubtaskCount{Done: 1, Total: 1}
	}
	return out, nil
}

func (m *mockStorage) CountProjectSteps(_ context.Context, _ []bson.ObjectID) (map[string]taskmodel.SubtaskCount, error) {
	return map[string]taskmodel.SubtaskCount{}, nil
}

func (m *mockStorage) SetClaim(ctx context.Context, id bson.ObjectID, c *taskmodel.Claim, now time.Time) (bool, error) {
	if m.setClaimFn != nil {
		return m.setClaimFn(ctx, id, c, now)
	}
	return true, nil
}

func (m *mockStorage) ClearClaim(ctx context.Context, id bson.ObjectID, actorID, ownerID string, force bool) error {
	if m.clearClaimFn != nil {
		return m.clearClaimFn(ctx, id, actorID, ownerID, force)
	}
	return nil
}

func (m *mockStorage) ClearClaimExact(ctx context.Context, id bson.ObjectID, actorID string, claimedAt time.Time) error {
	if m.clearClaimExactFn != nil {
		return m.clearClaimExactFn(ctx, id, actorID, claimedAt)
	}
	return nil
}

func (m *mockStorage) RenewClaim(ctx context.Context, id bson.ObjectID, now, until time.Time) (bool, error) {
	if m.renewClaimFn != nil {
		return m.renewClaimFn(ctx, id, now, until)
	}
	return false, nil
}

func (m *mockStorage) AppendClaimEvent(_ context.Context, _ bson.ObjectID, _ taskmodel.ClaimEvent) error {
	return nil
}

func (m *mockStorage) AddLink(_ context.Context, _ bson.ObjectID, _ taskmodel.Link, _ taskmodel.LinkChange) error {
	return nil
}

func (m *mockStorage) RemoveLink(_ context.Context, _ bson.ObjectID, _ string, _ taskmodel.LinkChange) error {
	return nil
}
