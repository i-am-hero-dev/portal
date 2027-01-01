package main

import (
	"context"
	"os"

	"iamhero.dev/internal/hookcli"
)

// hookCmd is the Claude Code hook: the event JSON arrives on stdin. It
// always returns 0, so it can never fail the session; it prints only the answer
// of the WAL check on Stop, and the other network work runs in a detached child
// (see hookcli.Main).
func hookCmd(ctx context.Context) int { return hookcli.Main(ctx, os.Stdin, os.Stdout) }
