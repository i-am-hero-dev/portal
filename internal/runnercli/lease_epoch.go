package runnercli

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"iamhero.dev/internal/runner/proto"
)

// ErrStaleEpoch means stop writing, even if the runner is still paired.
var ErrStaleEpoch = errors.New("stale epoch")

func setLeaseHeader(req *http.Request) {
	epoch, ok := proto.LeaseEpoch(req.Context())
	if ok || req.URL.Path == proto.PathLease {
		req.Header.Set(proto.LeaseHeader, strconv.FormatInt(epoch, 10))
	}
}

func staleResponse(resp *http.Response) bool {
	return resp.StatusCode == http.StatusConflict && resp.Header.Get(proto.LeaseHeader) == "stale"
}

func runEnded(err error) bool {
	return errors.Is(err, ErrRunGone) || errors.Is(err, ErrStaleEpoch)
}

// Readopt renews a keeper's persisted grant before replay. A preparing beat
// cannot move a running or waiting session backwards.
func (c *Client) Readopt(ctx context.Context, id string, epoch int64) (*proto.ReportReply, error) {
	if epoch <= 0 {
		return nil, ErrStaleEpoch
	}
	return c.confirmLease(proto.WithLeaseEpoch(ctx, epoch), id)
}
