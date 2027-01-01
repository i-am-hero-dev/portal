package main

import (
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/event"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/release/refresh"
	releasestore "iamhero.dev/internal/release/storage"
	"iamhero.dev/internal/secscan"
	scanholds "iamhero.dev/internal/secscan/holds"
	scanstore "iamhero.dev/internal/secscan/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// scanHolds holds the commits of findings. Its release service tells the open pages and
// has the branch read, as a hold that a person sets does.
func scanHolds(cfg *config.Config, tc client.Client, ses *mg.Session, projects *projectstore.MongoStorage, pub event.Publisher, store *scanstore.Mongo, github secscan.GitHub, log *zap.Logger) (*scanholds.Sweeper, error) {
	marks, err := newCandidates(ses, projects, log)
	if err != nil {
		return nil, err
	}
	starter := refresh.NewStarter(tc, cfg.Temporal.TaskQueue)
	marks.Wake(refresh.Announce(pub, log), starter.Start)
	return &scanholds.Sweeper{Store: store, Lines: releasestore.NewLines(ses), GitHub: github, Release: marks, Now: utc.Now, Log: log.Named("secscan.holds")}, nil
}
