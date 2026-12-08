package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"iamhero.dev/internal/runner/proto"
)

// githubURL is where branches are pushed (tests use a local bare repo).
var githubURL = "https://github.com/"

// Deliverer is what delivery needs from the hub (Client implements it).
type Deliverer interface {
	PushToken(ctx context.Context, runID, repo string) (string, error)
	OpenPR(ctx context.Context, runID string, req *proto.OpenPRRequest) (*proto.Delivery, error)
	Deliver(ctx context.Context, runID string, d *proto.Delivery) error
	// Handover asks the hub to move the run's task to review (auto runs).
	Handover(ctx context.Context, runID string) error
	// AttachFile sends a result file of a scratch auto run (HERO-189).
	AttachFile(ctx context.Context, runID, name string, data []byte) error
}

// GH runs the gh CLI (tests replace it). Commands are fixed; values come
// from checked repo / branch names.
var GH = func(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", args...) //nolint:gosec // fixed binary, checked arguments
	cmd.Dir = os.TempDir()                         // never inside a run folder: gh reads the repo it stands in
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1")
	out, err := cmd.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return "", fmt.Errorf("gh %s: %w: %s", args[0], err, strings.TrimSpace(string(ee.Stderr)))
	}
	return strings.TrimSpace(string(out)), err
}

// deliver pushes the branch of every repo folder that has new commits and
// opens a PR: with the machine's gh, else as the iamhero App, else it
// records why not (the "needs PR" flag on the task). HERO-170. stuck counts
// the repos with new commits that did not reach a PR (needs PR, guarded
// files, a failed record): the run then must not go to review.
func (w *Workspace) deliver(ctx context.Context, hub Deliverer, runID, title string, folders Folders) (stuck int, errs []error) {
	for _, dir := range folders.Repos {
		f, err := w.Reg.Find(dir)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		base, err := defaultBranch(ctx, f.Checkout)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		n, err := Git(ctx, f.Checkout, "rev-list", "--count", base+".."+f.Branch)
		if err != nil || n == "0" {
			continue // no new commits: nothing to deliver
		}
		// Guarded files (workflows, recipe, settings, CODEOWNERS): never
		// pushed with the owner's credentials by the runner (HERO-263).
		hits, gerr := guardedChanges(ctx, f.Checkout, base, f.Branch)
		if gerr != nil || len(hits) > 0 {
			stuck++
			if err := hub.Deliver(ctx, runID, ownerPushDelivery(f.Repo, f.Branch, hits, gerr)); err != nil {
				errs = append(errs, fmt.Errorf("record delivery of %s: %w", f.Repo, err))
			}
			continue
		}
		d := w.deliverOne(ctx, hub, runID, f.Repo, f.Branch, strings.TrimPrefix(base, "origin/"), f.Checkout, prTitle(f.TaskKey, title))
		if d.NeedsPR != "" {
			stuck++
		}
		if err := hub.Deliver(ctx, runID, d); err != nil {
			stuck++
			errs = append(errs, fmt.Errorf("record delivery of %s: %w", f.Repo, err))
		}
	}
	return stuck, errs
}

func (w *Workspace) deliverOne(ctx context.Context, hub Deliverer, runID, repo, branch, base, checkout, title string) *proto.Delivery {
	d := &proto.Delivery{Repo: repo, Branch: branch}
	var why []string
	if w.Cfg.NoGH {
		why = append(why, "gh skipped (noGH)")
	} else if login, err := ghCanPush(ctx, repo); err != nil {
		why = append(why, "gh: "+err.Error())
	} else if pr, err := ghDeliver(ctx, repo, branch, base, checkout, title); err != nil {
		why = append(why, "gh: "+err.Error())
	} else {
		d.By, d.PRURL, d.PRNumber = "gh:"+login, pr.url, pr.number
		return d
	}
	if got, err := appDeliver(ctx, hub, runID, repo, branch, base, checkout); err != nil {
		why = append(why, "App: "+err.Error())
	} else {
		return got
	}
	d.NeedsPR = trimReason("needs PR — " + strings.Join(why, "; "))
	return d
}

// ghCanPush returns the gh login when it may push to repo.
func ghCanPush(ctx context.Context, repo string) (string, error) {
	login, err := GH(ctx, "api", "user", "--jq", ".login")
	if err != nil || login == "" {
		return "", errors.New("not logged in")
	}
	perm, err := GH(ctx, "api", "repos/"+repo, "--jq", ".permissions.push")
	if err != nil || perm != "true" {
		return "", fmt.Errorf("%s has no push access to %s", login, repo)
	}
	return login, nil
}

type openedPR struct {
	url    string
	number int
}

// ghDeliver pushes with gh's credentials and opens (or finds) the PR.
func ghDeliver(ctx context.Context, repo, branch, base, checkout, title string) (*openedPR, error) {
	env := gitConfigEnv("credential.helper", "", "credential.https://github.com.helper", "!gh auth git-credential")
	if _, err := GitEnv(ctx, checkout, env, "push", githubURL+repo+".git", branch+":refs/heads/"+branch); err != nil {
		return nil, err
	}
	if pr, err := ghFindPR(ctx, repo, branch); err == nil {
		return pr, nil
	}
	if _, err := GH(ctx, "pr", "create", "--repo", repo, "--head", branch, "--base", base,
		"--title", title, "--body", "Agent run of "+strings.TrimPrefix(branch, "hero/")+" (iamhero)."); err != nil {
		return nil, err
	}
	return ghFindPR(ctx, repo, branch)
}

func ghFindPR(ctx context.Context, repo, branch string) (*openedPR, error) {
	out, err := GH(ctx, "pr", "list", "--repo", repo, "--head", branch, "--state", "open", "--json", "number,url", "--limit", "1")
	if err != nil {
		return nil, err
	}
	var prs []struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
	}
	if err := json.Unmarshal([]byte(out), &prs); err != nil || len(prs) == 0 {
		return nil, errors.New("no open PR")
	}
	return &openedPR{url: prs[0].URL, number: prs[0].Number}, nil
}

// appDeliver pushes with a one-hour App token from the hub, then asks the
// hub to open the PR as the App. The token goes to git through the
// environment only and is dropped after the push.
func appDeliver(ctx context.Context, hub Deliverer, runID, repo, branch, base, checkout string) (*proto.Delivery, error) {
	tok, err := hub.PushToken(ctx, runID, repo)
	if err != nil {
		return nil, err
	}
	auth := newGitAuth(tok)
	if _, err := GitEnv(ctx, checkout, auth.env, "push", githubURL+repo+".git", branch+":refs/heads/"+branch); err != nil {
		return nil, errors.New(auth.scrub(err.Error()))
	}
	return hub.OpenPR(ctx, runID, &proto.OpenPRRequest{Repo: repo, Head: branch, Base: base})
}

// gitConfigEnv turns key, value pairs into GIT_CONFIG_COUNT/KEY_n/VALUE_n.
func gitConfigEnv(kv ...string) []string {
	env := []string{"GIT_CONFIG_COUNT=" + strconv.Itoa(len(kv)/2)}
	for i := 0; i+1 < len(kv); i += 2 {
		n := strconv.Itoa(i / 2)
		env = append(env, "GIT_CONFIG_KEY_"+n+"="+kv[i], "GIT_CONFIG_VALUE_"+n+"="+kv[i+1])
	}
	return env
}

// prTitle is "HERO-1: title" (the same as the App's PRs).
func prTitle(taskKey, title string) string {
	if title == "" {
		return taskKey
	}
	return taskKey + ": " + title
}
