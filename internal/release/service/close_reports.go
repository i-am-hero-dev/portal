package service

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
)

// dropStaleReports leaves out the verdicts on a report that are late or whose hand-over a
// newer one replaced.
func (s *Service) dropStaleReports(ctx context.Context, taskID bson.ObjectID, f *release.CloseFacts) error {
	if !slices.ContainsFunc(f.Verdicts, func(v release.Verdict) bool { return !v.Report.IsZero() }) {
		return nil
	}
	handOvers, err := s.cfg.Verdicts.HandedOver(ctx, []bson.ObjectID{taskID})
	if err != nil {
		return err
	}
	newest := taskmodel.NewestHandOverComment(handOvers)
	f.Verdicts = slices.DeleteFunc(f.Verdicts, func(v release.Verdict) bool {
		return !v.Report.IsZero() && (v.Late || newest == nil || v.Report != newest.ID)
	})
	return nil
}
