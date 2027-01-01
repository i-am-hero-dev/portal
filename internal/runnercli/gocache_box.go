package runnercli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const (
	warmBoxAsk    = 500 * time.Millisecond // between two asks to remove the box
	warmBoxGiveUp = 2 * time.Minute        // then the docker client is killed
	warmBoxRemove = 20 * time.Second       // for one "docker rm -f"
)

var errBoxStays = errors.New("the warm-up container could not be ended")

// warmBoxName is one name per data folder, so two runners of a machine leave
// each other's box alone.
func warmBoxName(dataDir string) string {
	sum := sha256.Sum256([]byte(dataDir))
	return "iamhero-gocache-warm-" + hex.EncodeToString(sum[:6])
}

// removeWarmBox ends the warm-up container of this data folder; none is fine.
// Its own time limit: it runs when the caller's context is already over.
func removeWarmBox(ctx context.Context, dataDir string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), warmBoxRemove)
	defer cancel()
	// #nosec G204 -- a fixed command and a name made from a hash.
	out, err := exec.CommandContext(ctx, "docker", "rm", "-f", warmBoxName(dataDir)).CombinedOutput()
	if err != nil && !strings.Contains(string(out), "No such container") {
		return fmt.Errorf("remove the warm-up container: %w: %s", err, lastLines(string(out), 3))
	}
	return nil
}

// endBox runs a box's docker client; when ctx ends or the client fails, it removes the box.
// Gone = a removal succeeded after the client returned (a box still being made appears later).
// It asks again every so often until giveUp, then kills the client.
func endBox(ctx context.Context, run func(context.Context) ([]byte, error), remove func() error, every, giveUp time.Duration) ([]byte, error) {
	client, kill := context.WithCancel(context.WithoutCancel(ctx))
	defer kill()
	type result struct {
		out []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := run(client)
		done <- result{out, err}
	}()
	var last result
	returned := false
	select {
	case last = <-done:
		if last.err == nil {
			return last.out, nil
		}
		returned = true
	case <-ctx.Done():
	}
	limit := time.After(giveUp)
	for {
		removed := remove()
		if returned && removed == nil {
			return last.out, errors.Join(last.err, ctx.Err())
		}
		wait := done
		if returned {
			wait = nil
		}
		select {
		case last = <-wait:
			returned = true // asked once more at once
		case <-limit:
			if !returned {
				kill()
				<-done
			}
			// A client that had to be killed may have left a box that is not there yet.
			if err := remove(); err != nil || !returned {
				return last.out, errors.Join(last.err, ctx.Err(), errBoxStays, err)
			}
			return last.out, errors.Join(last.err, ctx.Err())
		case <-time.After(every):
		}
	}
}
