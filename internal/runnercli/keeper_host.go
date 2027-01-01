package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/keeper"
	"github.com/i-am-hero-dev/agents/providers/claude/claudehost"
	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/i-am-hero-dev/agents/transport"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// KeeperSpec persists only the stable session identity and its hub grant.
// The runtime recreates credentials outside the registry.
func KeeperSpec(run *proto.Run, sessionID string) host.Spec {
	manager := keeperManager()
	if manager == "unsupported" {
		manager = "detached"
	}
	result := ""
	if worksForResult(run) {
		result = "1"
	}
	stay := ""
	if run.Stay {
		stay = "1"
	}
	return host.Spec{ID: sessionID, Options: map[string]string{
		"keeperVersion": strconv.Itoa(keeper.Version), "keeperManager": manager,
		"runID": run.ID, "leaseEpoch": strconv.FormatInt(run.LeaseEpoch, 10),
		"title":  run.Title, // of the pull request
		"result": result,    // what its agent reports and leaves is handed over
		"stay":   stay,      // it waits for the next message after a turn
	}}
}

// KeeperRuntime resolves a session's sandbox and launcher after the hub
// confirmed this grant. The context carries the same epoch for later writes.
type KeeperRuntime func(ctx context.Context, runID, sessionID string) (client.SessionConfig, error)

// OpenKeeperHost gates both Create and registry replay. host.New calls
// TakeOver synchronously after Open, so checking the grant later would
// already have fenced the current keeper controller. Failed records stay on
// disk and are reported individually by Host.LoadErrors.
func (c *Client) OpenKeeperHost(ctx context.Context, dataDir string, runtime KeeperRuntime, onSaveError func(string, error)) (*host.Host, error) {
	return c.restoreKeeperHost(ctx, dataDir, runtime, onSaveError, 0, nil)
}
func (c *Client) restoreKeeperHost(ctx context.Context, dataDir string, runtime KeeperRuntime, onSaveError func(string, error), attachTimeout time.Duration, eligible func(string) bool) (*host.Host, error) {
	if dataDir == "" || runtime == nil {
		return nil, errors.New("keeper host requires a data directory and runtime")
	}
	registry, err := host.OpenRegistry(filepath.Join(dataDir, "keeper-registry"))
	if err != nil {
		return nil, fmt.Errorf("open keeper registry: %w", err)
	}
	open := func(spec host.Spec) (agent.Session, error) {
		id := spec.Options["runID"]
		if _, parseErr := bson.ObjectIDFromHex(id); parseErr != nil || spec.ID == "" {
			return nil, errors.New("invalid keeper run or session id")
		}
		if eligible != nil && !eligible(id) {
			return nil, errNotEligible
		}
		if err := checkKeeperVersion(dataDir, &spec); err != nil {
			return nil, err
		}
		epoch, parseErr := strconv.ParseInt(spec.Options["leaseEpoch"], 10, 64)
		if parseErr != nil || epoch <= 0 {
			return nil, ErrStaleEpoch
		}
		leaseCtx := proto.WithLeaseEpoch(ctx, epoch)
		beat, cancel := context.WithTimeout(leaseCtx, reportFor())
		reply, err := c.Readopt(beat, id, epoch)
		cancel()
		if err != nil {
			return nil, leaseError(id, fmt.Errorf("confirm keeper lease: %w", err))
		}
		// A hosted session is opened all the same: its follower stops the agent.
		if pl := spec.Options["pipeline"]; reply.Cancel && pl != keeperPipeline && pl != model.CodexPipeline {
			return nil, ErrRunGone
		}
		switch reply.State {
		case model.RunFailed:
			return nil, errors.Join(ErrRunGone, registry.Delete(spec.ID))
		case model.RunPreparing, model.RunRunning, model.RunWaiting:
		default:
			return nil, fmt.Errorf("keeper run state %q: %w", reply.State, ErrRunGone)
		}
		cfg, err := runtime(leaseCtx, id, spec.ID)
		if err != nil {
			return nil, fmt.Errorf("resolve keeper runtime: %w", err)
		}
		if spec.Options["pipeline"] == model.CodexPipeline {
			return openCodex(dataDir, &spec, c.serversOf(id))
		}
		if cfg.Keeper == nil {
			return nil, errors.New("keeper runtime missing")
		}
		if cfg.Transport == nil && cfg.Keeper.Inner != nil {
			cfg.Transport = cfg.Keeper.Inner
		}
		cfg.ID, cfg.Existing, cfg.Goal = spec.ID, spec.Existing, spec.Goal
		// Stored host events own the transcript, including after reattachment.
		cfg.Env = append(cfg.Env, "IAMHERO_RUNNER_SESSION_ID="+spec.ID)
		cfg.Committed = claudehost.CommittedFrom(spec.Committed)
		s, err := claudehost.Open(claudehost.Config{SessionConfig: cfg, Counted: spec.Counted})
		if err != nil {
			return nil, err
		}
		return &patientSession{Session: s, timeout: attachTimeout}, nil
	}
	return host.New(host.Config{RecoveryMessage: keeperRecoveryMessage, StallAfter: eventmodel.DefaultStuckAfter, Open: open, Registry: registry, OnSaveError: onSaveError})
}

// PrepareKeeper returns a matching registry record and runtime for a new
// session. Persist the spec only. The transport can carry gateway secrets.
func (c *Config) PrepareKeeper(binary string, run *proto.Run, id, work string, inner transport.Transport) (host.Spec, client.SessionConfig, error) {
	spec := KeeperSpec(run, id)
	if !filepath.IsAbs(work) {
		return spec, client.SessionConfig{}, errors.New("keeper requires an absolute workspace")
	}
	cfg, err := c.KeeperConfig(binary, run.ID, id, inner)
	if err != nil {
		return spec, cfg, err
	}
	spec.WorkDir = work
	if d, ok := cfg.Transport.(transport.DockerSandbox); ok {
		if filepath.Clean(work) != filepath.Clean(d.Sandbox.Workspace.HostPath) {
			return spec, cfg, errors.New("keeper workspace differs from Docker mount")
		}
		spec.Options["backend"] = SandboxDocker
	} else {
		cfg.WorkDir = work
	}
	// Keep the ownership hint outside the registry, which can be lost.
	if err = os.MkdirAll(cfg.Keeper.Dir, 0o700); err != nil {
		return spec, cfg, err
	}
	root, e := os.OpenRoot(cfg.Keeper.Dir)
	if e != nil {
		return spec, cfg, e
	}
	defer root.Close()
	if err = root.WriteFile("workspace", []byte(work), 0o600); err != nil {
		return spec, cfg, err
	}
	return spec, cfg, nil
}
