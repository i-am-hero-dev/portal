package apps

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/live"
	scanhandlers "iamhero.dev/internal/secscan/handlers"
	scansvc "iamhero.dev/internal/secscan/service"
	scanstore "iamhero.dev/internal/secscan/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// newScans builds the security scan pages; the waiter does the scans
// (cmd/waiter/secscan.go), which needs the GitHub App.
func newScans(ctx context.Context, ses *mg.Session, cfg *config.Config, pub event.Publisher, log *zap.Logger) func(protected fiber.Router, d *routeDeps) error {
	return func(protected fiber.Router, d *routeDeps) error {
		store := scanstore.New(ses)
		if err := store.EnsureIndexes(ctx); err != nil {
			return err
		}
		announce := announceProject(pub, live.ScanChangedTopic, log)
		scans := &scansvc.Settings{Store: store, Reads: store, Changed: func(ctx context.Context, projectID bson.ObjectID) {
			announce(ctx, tenant.MustGet(ctx), projectID)
		}}
		h := &scanhandlers.Handler{Scans: scans, Projects: d.projSvc, Ready: cfg.GitHubApp.AppID != "" && cfg.GitHubApp.PrivateKeyB64 != "", CanAsk: cfg.LLM.AnthropicKey != ""}
		h.RegisterRoutes(protected)
		return nil
	}
}
