package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// Two runs of an older runner that were made in the same second have one short
// name, and so one set of services. The run that ends first leaves them alone
// and hands its saved recipes over to the other one; the last stops them all.

// endedPrefix names the saved recipes of an ended run inside those of the run
// that still uses the services.
const endedPrefix = "ended-"

// shortNameMu keeps two runs from ending at once: each would see the other
// still there, or neither would.
var shortNameMu sync.Mutex

// otherOfShortName returns a run with saved recipes that uses the same short
// name, "" when there is none. Records of this version have their full name. A
// run whose recipes cannot be read could never stop the services, so it gets
// nothing; while its agent works, they stay and the next start tries again.
func otherOfShortName(data, run string) (string, error) {
	files, err := filepath.Glob(savedRecipesFile(data, run[:12]+"*"))
	if err != nil {
		return "", err
	}
	for _, f := range files {
		other := filepath.Base(filepath.Dir(f))
		if other == run || !runIDRe.MatchString(other) {
			continue
		}
		_, rcs, err := loadRecipes(data, other)
		if err != nil {
			if live, _ := inspectKeeper(data, other); live { //nolint:errcheck // an unreadable keeper counts as live
				return "", fmt.Errorf("run %s may still use the test services: %w", other, err)
			}
			continue
		}
		// Without recipes it stopped its own services already.
		if len(rcs) > 0 && rcs[0].Services == shortAgentName(run) {
			return other, nil
		}
	}
	return "", nil
}

// handOver moves the saved recipes of an ended run to the other one.
func handOver(data, run, other string) error {
	return os.Rename(recipesDir(data, run), filepath.Join(recipesDir(data, other), endedPrefix+run))
}

// stopSaved runs the teardowns saved in dir, then those handed over to it. Each
// that worked is taken out of the record; one that failed stays there for the
// next try and does not keep the others from running. The run folder of an ended
// run can belong to another run by now, the next one of its task too, so its
// hooks get none, and neither do those of a second try.
func stopSaved(data, dir, run string, log *zap.Logger) error {
	r, rcs, err := loadRecipesIn(data, dir, run)
	errs := make([]error, 0, len(rcs)+2)
	errs = append(errs, err)
	noFolder := dir != recipesDir(data, run) || teardownFailed(data, run)
	for _, rc := range rcs {
		folder := rc.Folder
		if noFolder {
			rc.Folder = ""
		}
		one := []*Recipe{rc}
		if err = stopServices(context.Background(), one, r, savedSecrets(r, one, log)); err == nil {
			err = forgetRecipe(dir, folder)
		}
		errs = append(errs, err)
	}
	ended, err := filepath.Glob(filepath.Join(dir, endedPrefix+"*"))
	errs = append(errs, err)
	for _, d := range ended {
		errs = append(errs, stopSaved(data, d, strings.TrimPrefix(filepath.Base(d), endedPrefix), log))
	}
	return errors.Join(errs...)
}

// savedSecrets opens the secrets the teardowns need.
func savedSecrets(r *proto.Run, rcs []*Recipe, log *zap.Logger) map[string]string {
	vals, err := openSecrets(r, rcs)
	if err != nil {
		// Names only. Most teardowns need no secret, so they still run.
		log.Warn("run secrets for the teardown", zap.String("run", r.ID), zap.Error(err))
	}
	return vals
}
