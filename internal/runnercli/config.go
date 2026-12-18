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
	// DataDir holds run folders and logs: on the big disk by default.
	DataDir string `json:"dataDir"`
	// MaxRuns and MinFreeGB are the limits the runner keeps and reports.
	MaxRuns   int `json:"maxRuns"`
	MinFreeGB int `json:"minFreeGB"`
	// MinFreeMemGB is the free memory kept before a run is taken
	// (0 = DefaultMinFreeMemGB).
	MinFreeMemGB int `json:"minFreeMemGB,omitempty"`
	// MaxFolders bounds the run folders kept on disk; above it the runner
	// takes no work (0 = DefaultMaxFolders).
	MaxFolders int `json:"maxFolders,omitempty"`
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

// DefaultDataDir is /Volumes/A/hero-runner when the big disk is mounted,
// else ~/hero-runner.
func DefaultDataDir() string {
	if st, err := os.Stat("/Volumes/A"); err == nil && st.IsDir() {
		return "/Volumes/A/hero-runner"
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "hero-runner"
	}
	return filepath.Join(home, "hero-runner")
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
