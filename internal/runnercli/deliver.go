package runnercli

import (
	"cmp"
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

// githubURL is where repos are fetched from and branches are pushed to.
const githubURL = "https://github.com/"

// repoURL is the git address of repo ("owner/name").
func (c *Config) repoURL(repo string) string { return cmp.Or(c.github, githubURL) + repo + ".git" }

// Deliverer is what delivery needs from the hub (Client implements it).
type Deliverer interface {
	PushToken(ctx context.Context, runID, repo string) (string, error)
	OpenPR(ctx context.Context, runID string, req *proto.OpenPRRequest) (*proto.Delivery, error)
	Deliver(ctx context.Context, runID string, d *proto.Delivery) error
	// Handover asks the hub to move the run's task to review (auto runs).
	Handover(ctx context.Context, runID string, noCommits bool) error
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
// files, a failed record): the run then must not go to review. way is how the
// commits leave, see deliver_way.go.
func (w *Workspace) deliver(ctx context.Context, hub Deliverer, runID, title string, folders Folders, way string) (stuck int, errs []error) {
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
		n, err := ownCommits(ctx, f.Checkout, headRefs+f.Branch, base)
		if err != nil || n == 0 {
			continue // no new commits: nothing to deliver
		}
		why, err := w.deliverFolder(ctx, hub, runID, title, f, base, way)
		if why != "" {
			stuck++
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return stuck, errs
}

// deliverFolder delivers the commits of one folder and records the outcome on
// the run. why is "" when they arrived, else the reason they did not.
func (w *Workspace) deliverFolder(ctx context.Context, hub Deliverer, runID, title string, f *Folder, base, way string) (why string, err error) {
	// Guarded files (workflows, recipe, settings, CODEOWNERS): never
	// pushed with the owner's credentials by the runner (HERO-263).
	hits, gerr := guardedChanges(ctx, f.Checkout, base, f.Branch)
	var d *proto.Delivery
	switch {
	case gerr != nil || len(hits.blocked) > 0:
		d = ownerPushDelivery(f.Repo, f.Branch, hits.blocked, gerr)
	case way == DeliverPR:
		d = w.deliverOne(ctx, hub, runID, f, shortBranch(base), prTitle(f.TaskKey, title), hits.note())
	case way == DeliverBranch:
		d = w.deliverBranch(ctx, hub, runID, f)
	default:
		d = &proto.Delivery{Repo: f.Repo, Branch: f.Branch, NeedsPR: trimReason("not delivered: this runner knows no hostedDelivery " + strconv.Quote(way))}
	}
	if err = hub.Deliver(ctx, runID, d); err != nil {
		err = fmt.Errorf("record delivery of %s: %w", f.Repo, err)
		return cmp.Or(d.NeedsPR, err.Error()), err
	}
	if d.NeedsPR == "" && f.Undelivered != "" {
		f.Undelivered = ""
		return "", w.Reg.Put(f)
	}
	return d.NeedsPR, nil
}

func (w *Workspace) deliverOne(ctx context.Context, hub Deliverer, runID string, f *Folder, base, title, note string) *proto.Delivery {
	d := &proto.Delivery{Repo: f.Repo, Branch: f.Branch}
	var why []string
	if w.Cfg.NoGH {
		why = append(why, "gh skipped (noGH)")
	} else if login, err := ghCanPush(ctx, f.Repo); err != nil {
		why = append(why, "gh: "+err.Error())
	} else if pr, err := w.ghDeliver(ctx, f, base, title, note); err != nil {
		why = append(why, "gh: "+err.Error())
	} else {
		d.By, d.PRURL, d.PRNumber = "gh:"+login, pr.url, pr.number
		return d
	}
	if got, err := w.appDeliver(ctx, hub, runID, f, base); err != nil {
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

// ghDeliver pushes with gh's credentials and opens (or finds) the PR. note is a line
// for its text.
func (w *Workspace) ghDeliver(ctx context.Context, f *Folder, base, title, note string) (*openedPR, error) {
	repo, branch := f.Repo, f.Branch
	if err := w.ghPush(ctx, f); err != nil {
		return nil, err
	}
	if pr, err := ghFindPR(ctx, repo, branch); err == nil {
		return pr, nil
	}
	if _, err := GH(ctx, "pr", "create", "--repo", repo, "--head", branch, "--base", base,
		"--title", title, "--body", strings.TrimSpace("Agent run of "+f.TaskKey+" (iamhero).\n\n"+note)); err != nil {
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

// appDeliver pushes as the App, then asks the hub to open the PR as the App.
func (w *Workspace) appDeliver(ctx context.Context, hub Deliverer, runID string, f *Folder, base string) (*proto.Delivery, error) {
	if err := w.appPush(ctx, hub, runID, f); err != nil {
		return nil, err
	}
	return hub.OpenPR(ctx, runID, &proto.OpenPRRequest{Repo: f.Repo, Head: f.Branch, Base: base})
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
