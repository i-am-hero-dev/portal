package config

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"iamhero.dev/pkg/reponame"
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
	// TagRepos are the repos (owner/name, comma separated) whose release
	// candidate iamhero tags for its deploy. Empty = none.
	TagRepos string `env:"RELEASE_TAG_REPOS"`
	// TestWorkflows names, per repo, the workflow that tests its default branch
	// (owner/name=file.yml, comma separated): iamhero starts it for a reviewed
	// commit whose own run was thrown out of the queue. Empty = never.
	TestWorkflows string `env:"RELEASE_TEST_WORKFLOWS"`
	// Libraries names, per library repo, the workflow that checks a version of it
	// before iamhero tags it (owner/name=owner/name/file.yml, comma separated).
	// Empty = no library is published by iamhero.
	Libraries string `env:"RELEASE_LIBRARIES"`
}

// TagRepoList is TagRepos in lower case.
func (c *GitHubAppConfig) TagRepoList() []string {
	return fields(strings.ToLower(c.TagRepos))
}

func fields(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' })
}

var workflowFile = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*\.ya?ml$`)

// TestWorkflowOf is TestWorkflows as a map, the repos in lower case.
func (c *GitHubAppConfig) TestWorkflowOf() (map[string]string, error) {
	out := map[string]string{}
	for _, f := range fields(c.TestWorkflows) {
		repo, file, _ := strings.Cut(f, "=")
		if !reponame.Valid(repo) || !workflowFile.MatchString(file) {
			return nil, fmt.Errorf("RELEASE_TEST_WORKFLOWS: %q is not owner/name=file.yml", f)
		}
		out[strings.ToLower(repo)] = file
	}
	return out, nil
}

// Library is a repo that iamhero publishes, with the repo and the file of the
// workflow that checks it first.
type Library struct{ Repo, CheckRepo, Workflow string }

// LibraryList is Libraries, the library repos in lower case.
func (c *GitHubAppConfig) LibraryList() ([]Library, error) {
	var out []Library
	for _, f := range fields(c.Libraries) {
		repo, check, _ := strings.Cut(f, "=")
		at := strings.LastIndex(check, "/")
		if at < 0 || !reponame.Valid(repo) || !reponame.Valid(check[:at]) || !workflowFile.MatchString(check[at+1:]) {
			return nil, fmt.Errorf("RELEASE_LIBRARIES: %q is not owner/name=owner/name/file.yml", f)
		}
		out = append(out, Library{Repo: strings.ToLower(repo), CheckRepo: check[:at], Workflow: check[at+1:]})
	}
	return out, nil
}

// VerdictRepos are the repos in which something waits for a review verdict: a tag
// or a run of the tests. A bad TestWorkflows stops the waiter, so it is not told here.
func (c *GitHubAppConfig) VerdictRepos() []string {
	out := c.TagRepoList()
	tested, err := c.TestWorkflowOf()
	if err != nil {
		return out
	}
	for repo := range tested {
		if !slices.Contains(out, repo) {
			out = append(out, repo)
		}
	}
	slices.Sort(out)
	return out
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
