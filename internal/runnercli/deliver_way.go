package runnercli

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"iamhero.dev/internal/runner/proto"
)

// How commits leave this machine: as a pull request from hero/<TASK>, which
// can then merge by itself (internal/automerge). A machine can be set to only
// push the branch of a hosted session (Config.HostedDelivery).
const (
	DeliverPR     = "pr"
	DeliverBranch = "branch"
)

// hostedDelivery is the way commits of hosted sessions leave.
func (c *Config) hostedDelivery() string { return cmp.Or(c.HostedDelivery, DeliverPR) }

// deliveryWay is the way of a run that is not a hosted session. One that took
// a hosted session over goes on as that session would have.
func (l *Loop) deliveryWay(r *proto.Run) string {
	if r.HostedCopy {
		return l.Cfg.hostedDelivery()
	}
	return DeliverPR
}

// deliverBranch pushes the task's branch and opens nothing.
func (w *Workspace) deliverBranch(ctx context.Context, hub Deliverer, runID string, f *Folder) *proto.Delivery {
	d := &proto.Delivery{Repo: f.Repo, Branch: f.Branch}
	var why []string
	if w.Cfg.NoGH {
		why = append(why, "gh skipped (noGH)")
	} else if login, err := ghCanPush(ctx, f.Repo); err != nil {
		why = append(why, "gh: "+err.Error())
	} else if err := w.ghPush(ctx, f); err != nil {
		why = append(why, "gh: "+err.Error())
	} else {
		d.By = "gh:" + login
		return d
	}
	if err := w.appPush(ctx, hub, runID, f); err != nil {
		why = append(why, "App: "+err.Error())
		d.NeedsPR = trimReason("branch not pushed — " + strings.Join(why, "; "))
		return d
	}
	d.By = "app:iamhero"
	return d
}

// ghPush pushes the branch with gh's credentials.
func (w *Workspace) ghPush(ctx context.Context, f *Folder) error {
	return w.pushBranch(ctx, f, ghCredentials())
}

// ghCredentials let git reach GitHub over https as gh's user.
func ghCredentials() []string {
	return gitConfigEnv("credential.helper", "", "credential.https://github.com.helper", "!gh auth git-credential")
}

// appPush pushes the branch with a one-hour App token from the hub. The token
// goes to git through the environment only and is dropped after the push.
func (w *Workspace) appPush(ctx context.Context, hub Deliverer, runID string, f *Folder) error {
	tok, err := hub.PushToken(ctx, runID, f.Repo)
	if err != nil {
		return err
	}
	auth := newGitAuth(tok)
	if err := w.pushBranch(ctx, f, auth.env); err != nil {
		return errors.New(auth.scrub(err.Error()))
	}
	return nil
}

// markPushed records what origin has now: a push to a URL does not. Missing,
// it only makes the branch look unpushed until the next fetch.
func markPushed(ctx context.Context, checkout, branch string) {
	_, _ = Git(ctx, checkout, "update-ref", "refs/remotes/origin/"+branch, "refs/heads/"+branch) //nolint:errcheck // see above
}
