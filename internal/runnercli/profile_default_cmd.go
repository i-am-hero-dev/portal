package runnercli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
)

// ProfileDefault sets the profile a session starts on when the owner does not
// pick one on the start screen. "-" goes back to the folder Claude itself
// uses (CLAUDE_CONFIG_DIR, else ~/.claude).
func ProfileDefault(w io.Writer, name string) error {
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}
	if name == "-" {
		cfg.DefaultProfile = ""
		if err = SaveConfig(cfg); err != nil {
			return err
		}
		fmt.Fprintln(w, "default login: the folder Claude itself uses (CLAUDE_CONFIG_DIR, else ~/.claude)")
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("home dir: %w", err)
	}
	for _, p := range cfg.ClaudeProfiles(os.Getenv, home) {
		if strings.EqualFold(p.Name, name) {
			cfg.DefaultProfile = p.Name
			if err = SaveConfig(cfg); err != nil {
				return err
			}
			fmt.Fprintf(w, "default login: %s\n", p.Name)
			return nil
		}
	}
	return fmt.Errorf("no profile named %q: iamhero profile list", name)
}

// applyDefaultRequest sets the default login the owner asked for on the
// runners page. It returns the config to go on with (the freshly saved one,
// or cfg when the request could not be applied) and the answer the runner
// sends to the hub with its next hello: applied, or refused with the reason
// (a profile this machine does not have, a folder gone since the last hello).
// The hub keeps asking until it has the answer, so applying twice must give
// the same result: setting the default that already is the default is fine.
func applyDefaultRequest(cfg *Config, name string, log *zap.Logger) (*Config, *model.DefaultChange) {
	if err := ProfileDefault(io.Discard, name); err != nil {
		log.Warn("default login request not applied", zap.String("profile", name), zap.Error(err))
		return cfg, &model.DefaultChange{Profile: name, Reason: err.Error()}
	}
	fresh, err := LoadConfig()
	if err != nil {
		log.Warn("reload the config after a default login request", zap.Error(err))
		return cfg, &model.DefaultChange{Profile: name, Reason: "saved, but the config could not be read back: " + err.Error()}
	}
	log.Info("default login changed on the owner's request", zap.String("profile", name))
	return fresh, &model.DefaultChange{Profile: name, Applied: true}
}
