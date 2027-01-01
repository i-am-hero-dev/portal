package apps

import (
	"context"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/wal"
	walsvc "iamhero.dev/internal/wal/service"
	walstore "iamhero.dev/internal/wal/storage"
	"iamhero.dev/pkg/mg"
)

// newWALService builds the project WAL on its storage. It returns nil (the
// WAL tools and page are not offered) when the indexes or the service cannot
// be made.
func newWALService(mongo *mg.Session, projects project.Service, publisher event.Publisher, log *zap.Logger) wal.Service {
	store := walstore.New(mongo)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := store.EnsureIndexes(ctx); err != nil {
		log.Error("wal disabled", zap.Error(err))
		return nil
	}
	svc, err := walsvc.New(walsvc.Config{Storage: store, Projects: walsvc.VisibleProjects{Projects: projects}, Publisher: publisher, Logger: log})
	if err != nil {
		log.Error("wal disabled", zap.Error(err))
		return nil
	}
	return svc
}
