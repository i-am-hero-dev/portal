package config

import (
	"strconv"
	"strings"
)

// GitHubAppConfig holds the GitHub App (HERO-96) that sends repo events
// (push, pull requests, issues, deployments) to /api/v1/github/webhook.
// It is separate from GitHubConfig, which is the OAuth login.
type GitHubAppConfig struct {
	AppID    string `env:"GITHUB_APP_ID"`
	ClientID string `env:"GITHUB_APP_CLIENT_ID"`
	// ClientSecret lets the install callback exchange GitHub's code for a
	// user token and check the person can access the installation (HERO-116).
	ClientSecret  string `env:"GITHUB_APP_CLIENT_SECRET"`
	PrivateKeyB64 string `env:"GITHUB_APP_PRIVATE_KEY_B64"`
	// WebhookSecret signs every delivery (X-Hub-Signature-256).
	WebhookSecret string `env:"GITHUB_WEBHOOK_SECRET"`
	// CI is the allow-list of apps whose check runs are @ci evidence (HERO-263).
	CI CIAppsConfig
}

// CIApps is the owner's allow-list of GitHub App ids whose check runs count
// as @ci scenario evidence (HERO-263): GITHUB_CI_APP_IDS, comma separated.
// Unset = GitHub Actions only (app id 15368); anyone with a token can create
// a check run of any name, so the app id says whose word it is.
type CIAppsConfig struct {
	IDs string `env:"GITHUB_CI_APP_IDS"`
}

// List parses the ids; bad items are skipped, an empty result means the
// default (GitHub Actions) is applied by the delivery service.
func (c CIAppsConfig) List() []int64 {
	var out []int64
	for _, f := range strings.Split(c.IDs, ",") {
		if n, err := strconv.ParseInt(strings.TrimSpace(f), 10, 64); err == nil && n > 0 {
			out = append(out, n)
		}
	}
	return out
}
