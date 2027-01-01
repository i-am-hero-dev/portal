package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

var _ agentevent.LivenessReader = (*Service)(nil)

// LivenessFor derives the liveness of each task from its bound sessions at
// the service clock. Read-only: it never touches the sessions. Tasks the
// caller may not see are the caller's concern (it passes IDs it loaded
// through the task service, which applies the area scope). Of another member's
// session only the state and the time are told.
func (s *Service) LivenessFor(ctx context.Context, taskIDs []bson.ObjectID) (model.LivenessMap, error) {
	out := model.LivenessMap{}
	sessions, err := s.cfg.Storage.SessionsForTasks(ctx, taskIDs)
	if err != nil {
		return nil, fmt.Errorf("load sessions: %w", err)
	}
	byTask := map[bson.ObjectID][]model.Session{}
	me := actor.OwnerOr(ctx, tenant.Get(ctx))
	for i := range sessions {
		if !sessions[i].SeenBy(me) {
			sessions[i] = sessions[i].ForOthers()
		}
		if id := sessions[i].TaskID; id != nil {
			byTask[*id] = append(byTask[*id], sessions[i])
		}
	}
	now := s.nowFn()
	for id, list := range byTask {
		if l, ok := model.ComputeLiveness(list, now); ok {
			out[id] = l
		}
	}
	return out, nil
}
