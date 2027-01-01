package runnercli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// Doctor runs the checks that warn before a run fails (HERO-156): each is
// ok / warn / fail with the fix in one sentence. Later tasks add their
// lines (repos and PR access in HERO-157/170, model endpoint in HERO-158).
type Doctor struct {
	// Run executes a probe command and returns its first output line;
	// tests replace it. Commands are fixed strings, never user input.
	Run func(ctx context.Context, name string, args ...string) (string, error)
	// FreeGB returns free space on the volume holding path.
	FreeGB func(path string) (float64, error)
	// FreeMemGB returns the memory the system can hand out now; nil = the
	// runner does not check memory (tests that do not care).
	FreeMemGB func() (float64, error)
	// AppAccess asks the hub whether the App can deliver to a repo (nil =
	// not asked). Answers are kept an hour: each ask mints a token.
	AppAccess func(ctx context.Context, repo string) (*proto.RepoAccess, error)
	// Profiles reads the Claude profiles and their accounts; nil = the
	// runner does not report profiles (tests that do not care).
	Profiles *ProfileReader

	// awake is set in the runner itself only.
	awake *alwaysAwake

	walks atomic.Bool // see canWalk; as of the last Checks

	mu       sync.Mutex
	appCache map[string]appAnswer
}

// NewDoctor creates a doctor that runs real commands.
func NewDoctor() *Doctor {
	return &Doctor{Run: runProbe, FreeGB: freeGB, FreeMemGB: freeMemGB, Profiles: NewProfileReader()}
}

// Checks returns the machine checks (pairing and online are added by the
// command, which knows whether the hub answered).
func (d *Doctor) Checks(ctx context.Context, cfg *Config) []model.Check {
	d.walks.Store(d.canWalk(ctx, cfg))
	out := make([]model.Check, 0, 6+2*len(cfg.Repos))
	out = append(out, d.limits(cfg), d.disk(cfg), d.herdr(ctx), d.container(ctx), d.memory(cfg))
	out = append(out, d.repos(ctx, cfg)...)
	out = append(out, d.delivery(ctx, cfg)...)
	if d.Profiles != nil {
		out = append(out, d.Profiles.Doctor(ctx, cfg, os.Getenv, homeDir())...)
	}
	out = append(out, d.gatewayCheck(ctx, cfg))
	out = append(append(out, keeperChecks(cfg)...), awakeChecks(cfg, d.awake, onMac)...)
	return append(out, hostEndpointCheck())
}

func (d *Doctor) limits(cfg *Config) model.Check {
	c := model.Check{Name: "limits", Level: model.CheckOK, Detail: fmt.Sprintf("max %d runs, keeps %d GB free", cfg.MaxRuns, cfg.MinFreeGB)}
	if cfg.MaxRuns < 1 {
		c.Level, c.Fix = model.CheckFail, "set maxRuns to 1 or more in "+mustConfigPath()
		return c
	}
	if err := cfg.checkPlaces(); err != nil {
		c.Level, c.Detail, c.Fix = model.CheckFail, err.Error(), "set codexPlaces below maxRuns in "+mustConfigPath()
	} else if cfg.CodexPlaces > 0 {
		c.Detail += fmt.Sprintf(", %d kept for Codex", cfg.CodexPlaces)
		if !cfg.CodexSessions {
			c.Level, c.Fix = model.CheckWarn, "Codex sessions are off: the kept places stay empty, turn codexSessions on or remove codexPlaces"
		}
	}
	return c
}

func (d *Doctor) disk(cfg *Config) model.Check {
	c := model.Check{Name: "disk"}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		c.Level, c.Detail, c.Fix = model.CheckFail, "cannot create "+cfg.DataDir, "mount the disk or set dataDir in "+mustConfigPath()
		return c
	}
	free, err := d.FreeGB(cfg.DataDir)
	if err != nil {
		c.Level, c.Detail, c.Fix = model.CheckFail, err.Error(), "check that "+cfg.DataDir+" is on a mounted disk"
		return c
	}
	c.Detail = fmt.Sprintf("%.0f GB free in %s", free, cfg.DataDir)
	c.Level = model.CheckOK
	if free < float64(cfg.MinFreeGB) {
		c.Level, c.Fix = model.CheckFail, fmt.Sprintf("free up space: runs need %d GB", cfg.MinFreeGB)
	}
	return c
}

func (d *Doctor) herdr(ctx context.Context) model.Check {
	// Hands-on runs open a space with herdr-app and follow it with hc
	// (herdr-core); the older `herdr` multiplexer is not used.
	v, err := d.Run(ctx, "hc", "--version")
	if err != nil {
		return model.Check{Name: "herdr", Level: model.CheckWarn, Detail: "hc (herdr-core) not found", Fix: "install herdr (herdr-app + hc) for hands-on runs"}
	}
	if _, aerr := d.Run(ctx, "herdr-app", "commands"); aerr != nil {
		return model.Check{Name: "herdr", Level: model.CheckWarn, Detail: v + ", herdr-app not found", Fix: "install the herdr app for hands-on runs"}
	}
	return model.Check{Name: "herdr", Level: model.CheckOK, Detail: v}
}

// container looks for Docker with a running daemon first (the agent box
// and the recipes' test databases run there), then Apple `container` (the
// agent box on a Mac set to agentSandbox "apple").
func (d *Doctor) container(ctx context.Context) model.Check {
	if v, err := d.Run(ctx, "docker", "version", "--format", "{{.Server.Version}}"); err == nil {
		return model.Check{Name: "container runtime", Level: model.CheckOK, Detail: "docker " + v}
	}
	if v, err := d.Run(ctx, "container", "--version"); err == nil {
		return model.Check{Name: "container runtime", Level: model.CheckWarn, Detail: "apple " + v + ", Docker is not running", Fix: "start Docker: agent boxes and test databases run there"}
	}
	return model.Check{Name: "container runtime", Level: model.CheckWarn, Detail: "neither a running Docker nor Apple container", Fix: "start Docker for auto runs"}
}

// repos checks each bound checkout: still there, origin still that repo.
func (d *Doctor) repos(ctx context.Context, cfg *Config) []model.Check {
	out := make([]model.Check, 0, len(cfg.Repos))
	for name := range cfg.Repos {
		c := model.Check{Name: "repo " + name, Level: model.CheckOK}
		path, err := cfg.checkout(name)
		switch {
		case err != nil:
			c.Level, c.Detail, c.Fix = model.CheckFail, err.Error(), "bind it again: iamhero repo add <checkout>"
		default:
			remote, rerr := Git(ctx, path, "config", "--get", "remote.origin.url")
			if got := RepoNameFromRemote(remote); rerr != nil || !strings.EqualFold(got, name) {
				c.Level, c.Detail, c.Fix = model.CheckFail, path+": origin is now "+got, "bind the right checkout: iamhero repo add <checkout>"
			} else {
				c.Detail = path
			}
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// delivery says per bound repo how a run's branch would leave (HERO-170):
// gh as whom, else the App, else nothing (warn: the task will show
// "needs PR").
func (d *Doctor) delivery(ctx context.Context, cfg *Config) []model.Check {
	names := make([]string, 0, len(cfg.Repos))
	for n := range cfg.Repos {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]model.Check, 0, len(names))
	for _, repo := range names {
		c := model.Check{Name: "delivery " + repo, Level: model.CheckOK}
		var ghWhy string
		if cfg.NoGH {
			ghWhy = "gh skipped (noGH)"
		} else if login, err := ghCanPush(ctx, repo); err == nil {
			c.Detail = "PRs by gh as " + login
			out = append(out, c)
			continue
		} else {
			ghWhy = "gh: " + err.Error()
		}
		if ok, why, verified := d.app(ctx, repo); ok {
			c.Detail = "PRs by the iamhero App (" + ghWhy + ")"
		} else if !verified {
			c.Level, c.Detail = model.CheckWarn, ghWhy+"; App: "+why
			c.Fix = "nothing to do: it is checked again"
		} else {
			c.Level, c.Detail = model.CheckWarn, ghWhy+"; App: "+why
			c.Fix = "gh auth login with push access, or install the iamhero GitHub App on " + repo
		}
		out = append(out, c)
	}
	return out
}

// hostEndpointCheck: this machine's model endpoint for auto runs whose
// project has none (HERO-158).
func hostEndpointCheck() model.Check {
	ep, err := LoadHostEndpoint()
	if err != nil {
		return model.Check{
			Name: "model endpoint", Level: model.CheckWarn, Detail: "none on this machine",
			Fix: "agent runs need one: set it per project on Settings → Runners, or here: iamhero endpoint set --base https://…",
		}
	}
	return model.Check{Name: "model endpoint", Level: model.CheckOK, Detail: "this machine: " + ep.Base + " ••••" + ep.Key[len(ep.Key)-4:] + " (a project's own endpoint wins)"}
}

// Failed reports whether any check failed.
func Failed(cs []model.Check) bool {
	for _, c := range cs {
		if c.Level == model.CheckFail {
			return true
		}
	}
	return false
}

func runProbe(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output() //nolint:gosec // fixed probe commands
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return line, nil
}

func freeGB(path string) (float64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, fmt.Errorf("statfs %s: %w", path, err)
	}
	return float64(st.Bavail) * float64(st.Bsize) / (1 << 30), nil
}

func mustConfigPath() string {
	p, err := ConfigPath()
	if err != nil {
		return "~/.config/iamhero/runner.json"
	}
	return p
}
