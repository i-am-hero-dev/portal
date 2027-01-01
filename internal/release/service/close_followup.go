package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
)

// addCovering reads what other tasks said about the commits of the task. said are the
// task's own verdicts.
func (s *Service) addCovering(ctx context.Context, taskID bson.ObjectID, key string, said []*taskmodel.Comment, f *release.CloseFacts) error {
	if !f.AsksOthers() {
		return nil
	}
	named := taskmodel.Named(said)
	if f.HandOver != nil {
		named = append(named, taskmodel.Named([]*taskmodel.Comment{f.HandOver})...)
	}
	there, err := delivery.Elsewhere(ctx, s.cfg.Deliveries, s.cfg.Verdicts, taskID, f.Delivery, named)
	if err != nil {
		return err
	}
	f.Lines = there.Lines
	for _, c := range there.Verdicts {
		f.Covering = append(f.Covering, release.VerdictOf(key, c))
	}
	return nil
}
