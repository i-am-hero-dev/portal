package runnercli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"go.uber.org/zap"
)

// teardownAgain is how often a teardown that failed is tried again.
const teardownAgain = 10 * time.Minute

// failedTeardown is the file, next to the saved recipes, that says: the run is
// over and its test services could not be stopped. Without it nothing tells such
// a run from one whose agent still uses them.
const failedTeardown = "failed"

func markFailedTeardown(data, run string) error {
	if _, err := os.Stat(savedRecipesFile(data, run)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil // handed over to another run, or nothing was saved
		}
		return err
	}
	return os.WriteFile(filepath.Join(recipesDir(data, run), failedTeardown), nil, 0o600)
}

func teardownFailed(data, run string) bool {
	_, err := os.Stat(filepath.Join(recipesDir(data, run), failedTeardown))
	return err == nil
}

// tearDownAgain tries the marked ones again until ctx ends, first after what
// started before it is done: that tries them too. Docker that did not
// answer for a while would otherwise leave their databases running until the
// next start of the runner, which can be days away.
func (p *keeperPool) tearDownAgain(ctx context.Context, data string, before <-chan struct{}, every time.Duration, log *zap.Logger) {
	p.wg.Go(func() {
		<-before
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(every):
			}
			marked, err := filepath.Glob(filepath.Join(recipesDir(data, "*"), failedTeardown))
			if err != nil {
				log.Warn("look for test services that still run", zap.Error(err))
			}
			for _, f := range marked {
				run := filepath.Base(filepath.Dir(f))
				if _, busy := p.busy.Load(run); !busy && ctx.Err() == nil {
					dropKit(data, run, log)
				}
			}
		}
	})
}
