package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// TaskStatesByRefs returns just the task state and ID for a runner's folder
// references. It preserves the same reference forms as GetByKey.
func (s *SearchQueryService) TaskStatesByRefs(ctx context.Context, refs []string) (map[string]*model.Task, error) {
	keys := make([]string, 0, len(refs))
	ids := make([]bson.ObjectID, 0, len(refs))
	normalized := make(map[string]string, len(refs))
	for _, ref := range refs {
		key := task.CleanRef(ref)
		if id, err := bson.ObjectIDFromHex(key); err == nil {
			ids = append(ids, id)
			key = id.Hex()
		} else {
			keys = append(keys, key)
		}
		normalized[ref] = key
	}
	found, err := s.storage.FindTaskStates(ctx, keys, ids)
	if err != nil {
		return nil, err
	}
	byKey := make(map[string]*model.Task, len(found))
	for _, t := range found {
		byKey[t.Key] = t
		byKey[t.ID.Hex()] = t
	}
	out := make(map[string]*model.Task, len(found))
	for ref, key := range normalized {
		if t := byKey[key]; t != nil {
			out[ref] = t
		}
	}
	return out, nil
}
