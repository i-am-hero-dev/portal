package runnercli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"iamhero.dev/internal/runner/proto"
)

var errGitPending = errors.New("the GitHub operation is pending")

// postGitOperation understands both the waiter response and an older hub's
// synchronous response. Polls carry the original identity and input.
func (c *Client) postGitOperation(ctx context.Context, path string, body, out any) (err error) {
	caller := ctx
	var own time.Time // what a refusal of this call named, while it keeps the next send back
	defer func() {
		if path != proto.PathRepoAccess && caller.Err() == nil {
			err = c.pause.leftOf(path, own, err)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	id := uuid.NewString()
	poll := false
	delay := time.NewTicker(350 * time.Millisecond)
	defer delay.Stop()
	for {
		// The doctor asks for repo access between two hellos: it must not wait there.
		done := func() {}
		if path != proto.PathRepoAccess {
			if done, err = c.pause.turn(ctx); err != nil {
				return err
			}
		}
		err = c.postWithOperation(ctx, path, body, out, id, poll)
		done()
		if !errors.Is(err, errNotSent) {
			own = time.Time{} // it was sent again: an earlier refusal is over
		}
		var hubErr *HubError
		switch {
		case errors.Is(err, errGitPending):
			poll = true
		case errors.As(err, &hubErr) && hubErr.Status >= 500:
			// Keep the same operation ID if the first response was lost.
		case errors.As(err, &hubErr) && hubErr.Status == http.StatusTooManyRequests &&
			path != proto.PathRepoAccess && c.pause.closedFor(bucketAPI, false) > 0:
			// The next turn waits for it.
			own = later(hubErr.reopens, c.pause.now().Add(c.pause.closedFor(bucketAPI, false)))
		default:
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: %w", errNotSent, ctx.Err())
		case <-delay.C:
		}
	}
}
