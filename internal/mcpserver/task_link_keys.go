package mcpserver

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

func (s *Server) taskLinkKeys(ctx context.Context, t *model.Task, v *TaskView) {
	ids := slices.Clone(t.DependsOn)
	if t.ParentTaskID != nil {
		ids = append(ids, *t.ParentTaskID)
	}
	if len(ids) == 0 {
		return
	}
	keys := make(map[bson.ObjectID]string, len(ids))
	if s.cfg.SearchQueries != nil {
		tasks, err := s.cfg.SearchQueries.ByIDs(ctx, ids)
		if err != nil {
			logctx.L(ctx, s.cfg.Logger).Warn("load linked task keys", zap.String("task", t.Key), zap.Error(err))
			return
		}
		for _, linked := range tasks {
			keys[linked.ID] = linked.Key
		}
	} else {
		for _, id := range ids {
			if linked, err := s.cfg.Tasks.GetByID(ctx, id.Hex()); err == nil {
				keys[id] = linked.Key
			}
		}
	}
	if t.ParentTaskID != nil {
		v.ParentKey = keys[*t.ParentTaskID]
	}
	for _, id := range t.DependsOn {
		if key := keys[id]; key != "" {
			v.DependsOn = append(v.DependsOn, key)
		}
	}
}
