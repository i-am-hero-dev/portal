// Run the same managed bootstrap and keeper as iamhero without initializing
// the hub and the runner test suite on both sides of every exec.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"iamhero.dev/internal/keepercli"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "keep" {
		os.Exit(2)
	}
	os.Exit(keeperProcess(os.Args[2:]))
}

func keeperProcess(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	code, err := keepercli.RunKeeper(ctx, args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return code
}
