package main

import (
	"context"
	"os"

	"iamhero.dev/internal/hookcli"
)

// hookCmd is the Claude Code hook: the event JSON arrives on stdin. It
// always returns 0 and prints nothing, so it can never fail or confuse the
// session; the network work runs in a detached child (see hookcli.Main).
func hookCmd(ctx context.Context) int { return hookcli.Main(ctx, os.Stdin) }
