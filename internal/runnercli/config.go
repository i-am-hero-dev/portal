// Package runnercli is the machine side of agent runs (HERO-156): the
// `iamhero …` commands that pair this machine with the hub, check it
// (doctor), keep it reported as online (serve) and install it as a launchd
// agent. The runner talks to the hub only over HTTPS with its runner token
// (HERO-153); it holds no Temporal or database credentials.
package runnercli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Config is what pairing leaves on the machine. It holds no secret: the
// runner token is in the keychain (see SecretStore).
type Config struct {
	// Hub is the hub's base URL, https except for localhost.
	Hub      string `json:"hub"`
	RunnerID string `json:"runnerID"`
	Name     string `json:"name"`
	// DataDir holds run folders and logs; set at pairing (DefaultDataDir).
	DataDir        string `json:"dataDir"`
	CodexSessions  bool   `json:"codexSessions,omitempty"`
	KeeperSessions bool   `json:"keeperSessions,omitempty"`
	// NoJudge: a person answers every request of a session without a sandbox.
	NoJudge bool `json:"noJudge,omitempty"`
	// TestJobs: this machine runs the tests of commits, one job of a kind at a time
	// and beside MaxRuns. The command comes from the project and runs as the user of
	// this machine, outside the agent's sandbox, because tests need Docker.
	TestJobs bool `json:"testJobs,omitempty"`
	// StayAwake keeps this Mac from sleep on mains power all the time that the runner
	// works, not only during a run: asleep it takes no work and nobody is told. The
	// display may turn off.
	StayAwake bool `json:"stayAwake,omitempty"`
	// MaxRuns and MinFreeGB are the limits the runner keeps and reports.
	MaxRuns int `json:"maxRuns"`
	// CodexPlaces of MaxRuns are kept for Codex sessions: other runs never take them.
	CodexPlaces int `json:"codexPlaces,omitempty"`
	MinFreeGB   int `json:"minFreeGB"`
	// MinFreeMemGB is the free memory kept before a run is taken
	// (0 = DefaultMinFreeMemGB).
	MinFreeMemGB int `json:"minFreeMemGB,omitempty"`
	// MaxFolders bounds the run folders kept on disk; above it the runner
	// takes no work (0 = DefaultMaxFolders).
	MaxFolders int `json:"maxFolders,omitempty"`
	// GoCacheGB keeps this machine's own Go build cache below that size, when GoCacheDir
	// is set. Not set = DefaultGoCacheGB, 0 = off.
	GoCacheGB *int `json:"goCacheGB,omitempty"`
	// GoCacheDir is the folder for the caches of the Go builds of this machine. Setting
	// it allows the runner to change the Go setting GOCACHE of this user to a folder in
	// it, again and again, and to remove Go build caches in it (gocache_folders.go).
	// Without it the runner touches neither. When it is taken away, or GoCacheGB is 0,
	// the runner puts the old GOCACHE back at its next start.
	GoCacheDir string `json:"goCacheDir,omitempty"`
	// DropOldWorktrees removes the worktrees of the bound checkouts that were made
	// by hand under the temp folders and are over (old_worktrees.go), and those of
	// reviews when the review ends (review_trees.go). Files that
	// git ignores go with them, so it is off by default.
	DropOldWorktrees bool `json:"dropOldWorktrees,omitempty"`
	// Repos binds a repo ("owner/name", as in repo: tags) to the owner's
	// checkout on this machine (`iamhero repo add`). Run folders are made
	// from it; the checkout itself is never switched to another branch.
	Repos map[string]string `json:"repos,omitempty"`
	// RetentionDays is how many days an idle, merged folder stays before the
	// sweep removes it, per repo ("owner/name") or for all ("default");
	// unset = DefaultRetention (HERO-221). Kept on the runner: the hub does
	// not know a machine's disk.
	RetentionDays map[string]int `json:"retentionDays,omitempty"`
	// NoGH skips the machine's gh for branch delivery and goes straight to
	// the iamhero GitHub App (when gh is logged in as the wrong person).
	NoGH bool `json:"noGH,omitempty"`
	// HostedDelivery is how the commits of a hosted session leave this
	// machine: DeliverPR (the default, "") or DeliverBranch.
	HostedDelivery string `json:"hostedDelivery,omitempty"`
	// HerdrSession was the session of the older `herdr` multiplexer; it is
	// read from old configs and ignored (hands-on runs use herdr-core).
	HerdrSession string `json:"herdrSession,omitempty"`
	// NoUpdate keeps this machine on the binary it has: the hub's newer
	// releases are not downloaded (a machine where you test local builds).
	NoUpdate bool `json:"noUpdate,omitempty"`
	// AgentSandbox is where an auto run's agent box runs: "docker" (the
	// default, "") or "apple" (Apple container, the way back).
	AgentSandbox string `json:"agentSandbox,omitempty"`
	// Profiles are the extra Claude config folders the owner named
	// (`iamhero profile add`). The folder path stays in this file: the hub
	// is told the name and whether the folder exists, never the path.
	Profiles []ProfileEntry `json:"profiles,omitempty"`
	// DefaultProfile is the name of the profile a session starts on when the
	// owner does not pick one; "" = the folder Claude itself would use
	// (CLAUDE_CONFIG_DIR, else ~/.claude). Set by `iamhero profile default`.
	DefaultProfile string `json:"defaultProfile,omitempty"`

	// github, claudeDir and agentImage stand in for https://github.com/, the
	// owner's own Claude folder and AgentImage in tests, so that these can run
	// in parallel. No file sets them; "" = the real ones.
	github, claudeDir, agentImage string
}

// SandboxRuntime is AgentSandbox or its default.
func (c *Config) SandboxRuntime() string {
	if c != nil && c.AgentSandbox == SandboxApple {
		return SandboxApple
	}
	return SandboxDocker
}

// DefaultMaxFolders is the run folder limit when none is set.
const DefaultMaxFolders = 20

// FolderLimit is MaxFolders or its default.
func (c *Config) FolderLimit() int {
	if c.MaxFolders > 0 {
		return c.MaxFolders
	}
	return DefaultMaxFolders
}

// RetentionFor is how long an idle, merged folder of repo is kept: the repo's
// own setting, else "default", else DefaultRetention. Zero or negative days
// are ignored: 0 would remove a folder the moment its task closes.
func (c *Config) RetentionFor(repo string) time.Duration {
	if c != nil {
		for _, key := range []string{strings.ToLower(repo), "default"} {
			for name, days := range c.RetentionDays {
				if strings.ToLower(name) == key && days > 0 {
					return time.Duration(days) * 24 * time.Hour
				}
			}
		}
	}
	return DefaultRetention
}

// Defaults of a new pairing.
const (
	DefaultMaxRuns   = 2
	DefaultMinFreeGB = 20
)

// DefaultDataDir is ~/.iamhero/runner. Only a first pairing reads it: the
// folder is stored in the config, so a paired machine keeps the one it has.
func DefaultDataDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "iamhero-runner"
	}
	return filepath.Join(home, ".iamhero", "runner")
}

// ConfigPath is ~/.config/iamhero/runner.json ($IAMHERO_RUNNER_CONFIG wins).
func ConfigPath() (string, error) {
	if p := os.Getenv("IAMHERO_RUNNER_CONFIG"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("home dir: %w", err)
	}
	return filepath.Join(home, ".config", "iamhero", "runner.json"), nil
}

// ErrNotPaired is a machine without a runner config.
var ErrNotPaired = errors.New("this machine is not paired: run `iamhero connect https://iamhero.dev`")

// LoadConfig reads the config.
func LoadConfig() (*Config, error) {
	p, err := ConfigPath()
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(p) //nolint:gosec // our own config path
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotPaired
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", p, err)
	}
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", p, err)
	}
	return &c, nil
}

// SaveConfig writes the config (0600, folder 0700).
func SaveConfig(c *Config) error {
	p, err := ConfigPath()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("config dir: %w", err)
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	return os.WriteFile(p, append(raw, '\n'), 0o600)
}

// CheckHubURL accepts https://host, or http only for localhost (dev hub).
func CheckHubURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("hub must be a URL like https://iamhero.dev, got %q", raw)
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"
	if u.Scheme != "https" && (u.Scheme != "http" || !local) {
		return "", fmt.Errorf("hub must use https (http only for localhost), got %q", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

// DefaultGoCacheGB is the limit of the machine's Go build cache without one in the config.
const DefaultGoCacheGB = 20

func (c *Config) goCacheLimit() int {
	if c.GoCacheGB == nil {
		return DefaultGoCacheGB
	}
	return *c.GoCacheGB
}

// checkPlaces refuses kept places that would leave none for other work, or are negative.
func (c *Config) checkPlaces() error {
	if c.CodexPlaces == 0 || (c.CodexPlaces > 0 && c.CodexPlaces < c.MaxRuns) {
		return nil
	}
	return fmt.Errorf("codexPlaces is %d and maxRuns is %d: codexPlaces has to be at least 0 and smaller than maxRuns", c.CodexPlaces, c.MaxRuns)
}
