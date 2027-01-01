package main

import (
	"context"
	"encoding/json"
	"io"
	"strconv"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli"
)

func sessionApproval(ctx context.Context, args []string, w io.Writer) int {
	epoch, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || epoch <= 0 {
		return exit(errUsage)
	}
	q := proto.ApprovalExchange{Session: args[2], Op: proto.ApprovalList}
	if len(args) == 5 {
		if args[4] != proto.Allow && args[4] != proto.Deny {
			return exit(errUsage)
		}
		q.Op, q.Handle, q.Decision = proto.ApprovalAnswer, args[3], args[4]
	}
	cfg, token, err := paired()
	if err != nil {
		return exit(err)
	}
	result, err := runnercli.NewClient(cfg.Hub, token).SessionApprovals(proto.WithLeaseEpoch(ctx, epoch), args[0], &q)
	if err != nil {
		return exit(err)
	}
	return exit(json.NewEncoder(w).Encode(result))
}
