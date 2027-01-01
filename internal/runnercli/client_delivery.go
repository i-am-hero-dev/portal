package runnercli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"iamhero.dev/internal/runner/proto"
)

// PushToken asks the hub for a one-hour App token for one repo of a run.
func (c *Client) PushToken(ctx context.Context, runID, repo string) (string, error) {
	var out proto.PushToken
	if err := c.postGitOperation(ctx, fmt.Sprintf(proto.PathPushTokenFmt, url.PathEscape(runID)), proto.RepoRequest{Repo: repo}, &out); err != nil {
		return "", err
	}
	return out.Token, nil
}

// PullToken asks the hub for a read-only App token for one repo of a run
// (mirror fetches). A hub without the endpoint (404) gets the
// push token as before, so a runner newer than its hub still fetches.
func (c *Client) PullToken(ctx context.Context, runID, repo string) (string, error) {
	var out proto.PushToken
	err := c.postGitOperation(ctx, fmt.Sprintf(proto.PathPullTokenFmt, url.PathEscape(runID)), proto.RepoRequest{Repo: repo}, &out)
	var he *HubError
	if errors.As(err, &he) && he.Status == http.StatusNotFound && strings.Contains(he.Message, "Cannot POST") {
		return c.PushToken(ctx, runID, repo)
	}
	if err != nil {
		return "", err
	}
	return out.Token, nil
}

// OpenPR asks the hub to open the run's PR as the App.
func (c *Client) OpenPR(ctx context.Context, runID string, req *proto.OpenPRRequest) (*proto.Delivery, error) {
	var out proto.Delivery
	if err := c.postGitOperation(ctx, fmt.Sprintf(proto.PathOpenPRFmt, url.PathEscape(runID)), req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Deliver records how a repo's branch of a run was delivered.
func (c *Client) Deliver(ctx context.Context, runID string, d *proto.Delivery) error {
	var none struct{}
	err := c.post(ctx, fmt.Sprintf(proto.PathDeliveryFmt, url.PathEscape(runID)), d, &none)
	if errors.Is(err, errNoContent) {
		return nil
	}
	return err
}

// RepoAccess asks whether the App can deliver to repo.
func (c *Client) RepoAccess(ctx context.Context, repo string) (*proto.RepoAccess, error) {
	var out proto.RepoAccess
	if err := c.postGitOperation(ctx, proto.PathRepoAccess, proto.RepoRequest{Repo: repo}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Handover asks the hub to move the run's task to review.
func (c *Client) Handover(ctx context.Context, runID string, noCommits bool) error {
	var none struct{}
	err := c.post(ctx, fmt.Sprintf(proto.PathHandoverFmt, url.PathEscape(runID)), proto.Handover{NoCommits: noCommits}, &none)
	if errors.Is(err, errNoContent) {
		return nil
	}
	return err
}

// PostReview sends a check@v1 run's review to the hub, which stores it on
// the task (back moves a task in review to todo).
func (c *Client) PostReview(ctx context.Context, runID string, rv *proto.RunReview) error {
	var none struct{}
	err := c.post(ctx, fmt.Sprintf(proto.PathReviewFmt, url.PathEscape(runID)), rv, &none)
	if errors.Is(err, errNoContent) {
		return nil
	}
	return err
}
