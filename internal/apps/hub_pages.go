// Package apps — hub_pages.go wires task pages: the service, the pages host
// (agent HTML on its own domain) and the hub-side upload route and panel.
package apps

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	agenteventhandlers "iamhero.dev/internal/agentevent/handlers"
	agenteventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/objectjob"
	"iamhero.dev/internal/page"
	"iamhero.dev/internal/settingscheck"
	"iamhero.dev/pkg/mg"
)

// wirePages builds the page service and, when PAGES_BASE_URL is set, mounts
// the pages host router. It must run right after the app is created: the
// router answers every request for the pages host and has to come before every
// hub middleware (session cookies, first-visit cookie, the hub's own security
// headers), so none of them runs for agent HTML.
func wirePages(app *fiber.App, cfg *config.Config, ses *mg.Session, log *zap.Logger) (*page.Service, error) {
	var blobs page.Blobs = page.NewMongoBlobs(ses.Collection("pageBlobs"))
	if cfg.R2.Enabled() {
		r2, err := attachment.NewR2(cfg.R2.Endpoint, cfg.R2.Bucket, cfg.R2.AccessKeyID, cfg.R2.SecretKey)
		if err != nil {
			return nil, fmt.Errorf("init r2 for pages: %w", err)
		}
		blobs = page.NewR2Blobs(r2)
	}
	svc := page.New(ses, blobs).WithLogger(log.Named("pages"))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := svc.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure page indexes: %w", err)
	}
	if !cfg.Pages.Enabled() {
		log.Info("task pages off: PAGES_BASE_URL not set")
		return svc, nil
	}
	hub, err := url.Parse(cfg.App.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse APP_BASE_URL: %w", err)
	}
	hubOrigin := hub.Scheme + "://" + hub.Host
	tasks := page.HostConfig{
		Host:         cfg.Pages.Host(),
		PagesOrigin:  cfg.Pages.BaseURL,
		HubOrigin:    hubOrigin,
		AbuseContact: cfg.Pages.AbuseContact,
	}
	if cfg.Pages.PublicBaseURL != "" {
		// Public pages get a registrable domain of their own: a flagged public
		// page can get that domain blocked without touching the task pages
		// the hub frames. Each host serves one kind; the old /p/ links on the
		// task pages host are redirected.
		tasks.OnlyKind, tasks.PublicRedirectTo = page.KindQuestions, cfg.Pages.PublicBaseURL
		page.Mount(app, page.HostConfig{
			Host:         cfg.Pages.PublicHost(),
			PagesOrigin:  cfg.Pages.PublicBaseURL,
			HubOrigin:    hubOrigin,
			AbuseContact: cfg.Pages.AbuseContact,
			OnlyKind:     page.KindPublic,
		}, svc, log.Named("pages-public"))
		log.Info("public pages on their own host", zap.String("host", cfg.Pages.PublicHost()))
	}
	page.Mount(app, tasks, svc, log.Named("pages"))
	log.Info("task pages on", zap.String("host", cfg.Pages.Host()))
	return svc, nil
}

// notifyPages tells a tenant's open pages that a task's page list changed, so
// the Pages panel follows an agent's upload without a reload. A public page has
// no task: the list in the settings changed.
func notifyPages(svc *page.Service, hub *live.Hub) {
	if svc == nil || hub == nil {
		return
	}
	svc.SetNotifier(func(tenantID, taskID string) {
		if taskID == "" {
			hub.SettingsList(tenantID, live.ListPages)
			return
		}
		hub.TaskPanel(tenantID, taskID, "pages")
	})
}

// pagesBodyLimit is Fiber's request body limit: large enough for one page.
// Every other route is held to defaultBodyLimit by capBodies.
const (
	pagesBodyLimit   = page.MaxSize + 1<<20
	defaultBodyLimit = 6 << 20
)

// capBodies keeps the 6 MB limit of every route except the page upload.
// Fiber has one body limit for the whole app; it was raised to fit a page, so
// the rest is checked here. The body is already read when this runs (memory
// only; Caddy caps requests at 50 MB), the check refuses it before a handler
// uses it.
func capBodies(c fiber.Ctx) error {
	path := strings.TrimSuffix(c.Path(), "/")
	if c.Method() == fiber.MethodPost && (strings.EqualFold(path, agenteventhandlers.TranscriptUploadPath) || strings.EqualFold(path, agenteventmodel.TranscriptDeltaPath)) {
		// The transcript handler bounds the inflated head and the cleaner
		// bounds the full document. Body here would inflate it before either.
		if len(c.Request().Body()) > defaultBodyLimit {
			return fiber.ErrRequestEntityTooLarge
		}
		return c.Next()
	}
	if len(c.Body()) > defaultBodyLimit && !isPageUpload(c.Path()) {
		return fiber.ErrRequestEntityTooLarge
	}
	return c.Next()
}

func isPageUpload(path string) bool {
	const prefix = "/page-uploads/"
	return len(path) > len(prefix) && path[:len(prefix)] == prefix
}

// allowPageFrames lets hub pages frame the pages host, and the public pages
// host when there is one, and nothing else. The hub has no other iframe, so a
// hub page cannot be made to frame a foreign site. It runs after
// securityHeaders, which sets the baseline policy.
func allowPageFrames(pagesOrigin, publicOrigin string) fiber.Handler {
	policy := hubCSP + "; frame-src " + pagesOrigin
	if publicOrigin != "" {
		policy += " " + publicOrigin
	}
	return func(c fiber.Ctx) error {
		c.Set("Content-Security-Policy", policy)
		return c.Next()
	}
}

func wirePageJobs(pages *page.Service, cfg *config.Config, tc client.Client, rdb redis.UniversalClient) {
	if cfg.R2.Enabled() {
		pages.WithObjectDeletion(objectjob.Deleter{Client: tc, Queue: cfg.Temporal.TaskQueue}.Delete)
		if tc != nil {
			pages.WithCopyJobs(page.TemporalCopies{Client: tc, Queue: cfg.Temporal.TaskQueue, Results: settingscheck.Results{Redis: rdb}})
			pages.WithDirectUploads(objectjob.TemporalStaging{Client: tc, Queue: cfg.Temporal.TaskQueue, Kind: "pages"})
		}
	}
}
