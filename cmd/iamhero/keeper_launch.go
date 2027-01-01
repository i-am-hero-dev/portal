package main

import (
	"context"
	"io"

	"iamhero.dev/internal/keepercli"
)

func keepCommand(ctx context.Context, args []string, _ io.Writer) int {
	code, err := keepercli.RunKeeper(ctx, args)
	if err == keepercli.ErrKeeperUsage {
		return exit(errUsage)
	}
	if err != nil {
		return exit(err)
	}
	return code
}
