// Package apps — hub_wire_features.go wires attachments, the task
// assistant and MCP OAuth (moved out of NewHub to keep hub.go reviewable).
package apps

import (
	"context"
	"fmt"
	"github.com/redis/go-redis/v9"
	"iamhero.dev/internal/settingscheck"
	"strconv"

	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/assistant"
	"iamhero.dev/internal/attachment"
	auditstorage "iamhero.dev/internal/audit/storage"
	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/embedding"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/highlight"
	"iamhero.dev/internal/oauth"
	"iamhero.dev/internal/objectjob"
	"iamhero.dev/internal/project"
	pushhandlers "iamhero.dev/internal/push/handlers"
	"iamhero.dev/internal/push/testjob"
	pushwiring "iamhero.dev/internal/push/wiring"
	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/mg"
)

// wireAttachments builds the attachment service; bytes go to R2 when it is
// configured, otherwise into MongoDB.
// fileDeps are the services about reading what is on a task.
type fileDeps struct {
	att    *attachment.Service
	repo   *repofile.Service // copies of linked repo files; nil where nothing reads them
	stored *repofile.Store
	hl     *highlight.Service
	emb    *embedding.Service
	ctxs   *contexts.Service     // context registry (HERO-319)
	vaults *vault.Service        // vault file links (HERO-119); links off without signing keys
	push   *pushhandlers.Handler // Web Push settings and subscriptions (HERO-235)
}

// wireFiles builds the attachment, highlight, embedding and vault services.
func wireFiles(ctx context.Context, tc client.Client, ses *mg.Session, rdb *redis.Client, cfg *config.Config, ents entitlements.Checker, log *zap.Logger) (*fileDeps, error) {
	att, err := wireAttachments(ctx, ses, cfg, log)
	if err != nil {
		return nil, err
	}
	if tc != nil {
		att.WithDirectUploads(objectjob.TemporalStaging{Client: tc, Queue: cfg.Temporal.TaskQueue, Kind: "attachments"})
	}
	if cfg.R2.Enabled() {
		att.WithObjectDeletion(objectjob.Deleter{Client: tc, Queue: cfg.Temporal.TaskQueue}.Delete)
	}
	d := &fileDeps{att: att, hl: highlight.New(ses)}
	if err = d.wireRepoFiles(ctx, tc, ses, cfg, log); err != nil {
		return nil, err
	}
	if err = d.hl.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure highlight indexes: %w", err)
	}
	if d.emb, err = wireEmbeddings(ctx, tc, ses, cfg, log); err != nil {
		return nil, err
	}
	if d.ctxs, err = wireContexts(ctx, ses, log); err != nil {
		return nil, err
	}
	reviewContexts(d.ctxs, tc, cfg, log)
	if d.vaults, err = wireVaults(ctx, ses, cfg, log); err != nil {
		return nil, err
	}
	pushSvc, err := pushwiring.Build(ctx, ses, cfg.Push, log)
	if err != nil {
		return nil, err
	}
	pushSvc.SetEntitlements(ents) // push is a plan feature (HERO-260)
	d.push = pushhandlers.New(pushSvc, authmw.GetUserIDFromSession)
	if tc != nil && pushSvc.Enabled() {
		d.push.WithTests(testjob.Starter{Client: tc, Queue: cfg.Temporal.TaskQueue, Results: settingscheck.Results{Redis: rdb}})
	}
	return d, nil
}

// wireVaults builds the vault service. Bad signing keys stop the hub (a
// typo must not silently switch links off); no keys just leaves them off.
func wireVaults(ctx context.Context, ses *mg.Session, cfg *config.Config, log *zap.Logger) (*vault.Service, error) {
	keys, err := vault.ParseKeyring(cfg.Vault.SigningKeys)
	if err != nil {
		return nil, err
	}
	st := vault.NewStore(ses.Collection("vaults"))
	if err := st.EnsureIndexes(ctx); err != nil {
		return nil, err
	}
	if keys == nil {
		log.Info("vault links off: VAULT_SIGNING_KEYS not set")
	}
	return vault.New(st, keys, auditstorage.NewMongoStorage(ses, log.Named("audit"))), nil
}

func wireAttachments(ctx context.Context, ses *mg.Session, cfg *config.Config, log *zap.Logger) (*attachment.Service, error) {
	svc := attachment.New(ses)
	if cfg.R2.Enabled() {
		r2, err := attachment.NewR2(cfg.R2.Endpoint, cfg.R2.Bucket, cfg.R2.AccessKeyID, cfg.R2.SecretKey)
		if err != nil {
			return nil, fmt.Errorf("init r2: %w", err)
		}
		svc.WithBlobs(r2)
		log.Info("attachments stored in R2", zap.String("bucket", cfg.R2.Bucket))
	}
	if err := svc.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure attachment indexes: %w", err)
	}
	if err := svc.EnsureLinkIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure upload link indexes: %w", err)
	}
	if err := svc.EnsureDownloadLinkIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure download link indexes: %w", err)
	}
	return svc, nil
}

// wireAssistant builds the per-task assistant. Without ASSISTANT_URL the
// runner is nil and the Assistant tab says it is off.
func wireAssistant(ctx context.Context, ses *mg.Session, cfg *config.Config, tasks task.Service, tokens apitoken.Service, files assistant.FileAdder, log *zap.Logger) (*assistant.Service, error) {
	store := assistant.NewStore(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure assistant indexes: %w", err)
	}
	var runner *assistant.Runner
	if cfg.Assistant.Enabled() {
		runner = assistant.NewRunner(cfg.Assistant.URL, cfg.Assistant.Secret)
		log.Info("assistant enabled", zap.String("model", cfg.Assistant.Model))
	}
	dayUSD, _ := strconv.ParseFloat(cfg.Assistant.DayUSD, 64) //nolint:errcheck // bad value → 0 → assistant refuses, logged below
	if dayUSD <= 0 {
		log.Warn("ASSISTANT_DAY_USD is not a positive number; the assistant will refuse turns")
	}
	return assistant.NewService(assistant.Config{
		MCPURL: cfg.App.BaseURL + "/mcp", Model: cfg.Assistant.Model, TurnUSD: cfg.Assistant.TurnUSD, DayUSD: dayUSD,
	}, store, runner, tasks, tokens, log.Named("assistant")).WithFiles(files), nil
}

// wireOAuth builds the MCP OAuth endpoints; the consent page offers the
// user's project areas (area-limited tokens).
func wireOAuth(ctx context.Context, ses *mg.Session, cfg *config.Config, tokens apitoken.Service, projects project.Service, log *zap.Logger) (*oauth.Handler, error) {
	store := oauth.NewMongoStorage(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure oauth indexes: %w", err)
	}
	return oauth.NewHandler(oauth.NewService(store, tokens, log.Named("oauth")), cfg.App.BaseURL, projects), nil
}
