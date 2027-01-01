package runnercli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

var nonName = regexp.MustCompile(`[^a-z0-9]+`)

// RunnerName turns a hostname into a runner name the hub takes: lower case,
// digits and dashes, without ".local" or the domain.
func RunnerName(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimSuffix(h, ".local")
	if i := strings.IndexByte(h, '.'); i > 0 {
		h = h[:i]
	}
	h = strings.Trim(nonName.ReplaceAllString(h, "-"), "-")
	if len(h) > 63 {
		h = strings.TrimRight(h[:63], "-")
	}
	if h == "" {
		return "runner"
	}
	return h
}

// Connect pairs this machine with hub: it prints the code and the link,
// waits for the owner's decision, then stores the token and the config.
func Connect(ctx context.Context, w io.Writer, hubURL string, secrets SecretStore) (*Config, error) {
	hub, err := CheckHubURL(hubURL)
	if err != nil {
		return nil, err
	}
	host, err := os.Hostname()
	if err != nil {
		host = "unknown"
	}
	c := NewClient(hub, "")
	p, err := c.Pair(ctx, RunnerName(host), host)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(w, "Pairing %s as %q.\n\n    code  %s\n\nApprove it on %s\n(the code lasts %d minutes)\n", host, RunnerName(host), p.Code, p.URL, p.ExpiresIn/60)
	every := time.Duration(max(p.Interval, 1)) * time.Second
	for {
		got, err := c.Poll(ctx, p.Secret)
		switch {
		case errors.Is(err, ErrPairingGone):
			return nil, err
		case err != nil:
			// A network blip: keep waiting, the pairing's expiry ends it.
		case got.State == "denied":
			return nil, errors.New("the pairing was denied on the hub")
		case got.State == "approved":
			return save(w, hub, got.RunnerID, got.Name, got.Token, secrets)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(every):
		}
	}
}

// SavePairing stores a runner the hub created by another way than Connect
// (one `iamhero login` for the whole machine).
func SavePairing(w io.Writer, hub, id, name, token string, secrets SecretStore) error {
	_, err := save(w, hub, id, name, token, secrets)
	return err
}

// save keeps the token in the secret store and writes the config, keeping
// limits and data dir of an earlier pairing. A config that is there but cannot
// be read stops it: writing a new one would lose the data dir and the repos.
func save(w io.Writer, hub, id, name, token string, secrets SecretStore) (*Config, error) {
	cfg, err := LoadConfig()
	if errors.Is(err, ErrNotPaired) {
		cfg, err = &Config{DataDir: DefaultDataDir(), MaxRuns: DefaultMaxRuns, MinFreeGB: DefaultMinFreeGB}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the runner config of an earlier pairing is broken, fix or remove it and pair again: %w", err)
	}
	if err := secrets.Set(token); err != nil {
		return nil, err
	}
	cfg.Hub, cfg.RunnerID, cfg.Name = hub, id, name
	if err := SaveConfig(cfg); err != nil {
		return nil, err
	}
	fmt.Fprintf(w, "\nPaired as %s. Token in %s, config in %s.\nNext: iamhero doctor, then iamhero install\n", name, WhereToken(), mustConfigPath())
	return cfg, nil
}
