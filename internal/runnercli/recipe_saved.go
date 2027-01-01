package runnercli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A run's test services can outlive the runner process that started them: a
// hosted session goes on while the runner restarts, and a crash ends an auto
// run without its teardown. So what the teardown hooks need is written down
// next to the recipe snapshots, before setup starts anything.

// savedRecipes is that file. Secrets are the sealed values as the hub sent
// them, only those the recipes need: they open with the runner's key alone,
// which is not kept in the data folder.
type savedRecipes struct {
	Task string `json:"task"`
	// Services is the IAMHERO_RUN that setup named the services after.
	// Files of an older runner do not have it: that one gave the short name.
	Services string            `json:"services,omitempty"`
	Secrets  map[string]string `json:"secrets,omitempty"`
	Recipes  []savedRecipe     `json:"recipes"`
}

type savedRecipe struct {
	Repo     string `json:"repo"`
	Folder   string `json:"folder"` // the run folder
	Checkout string `json:"checkout"`
	Dir      string `json:"dir"` // the snapshot
}

// recipesDir holds a run's recipe snapshots: in the data dir, outside every
// folder the agent can write (runs/<TASK> is mounted into its box).
func recipesDir(data, run string) string { return filepath.Join(data, "recipes", run) }

func savedRecipesFile(data, run string) string {
	return filepath.Join(recipesDir(data, run), savedRecipesName)
}

const savedRecipesName = "teardown.json"

func saveRecipes(data string, r *proto.Run, rcs []*Recipe) error {
	s := savedRecipes{Task: r.TaskKey, Services: agentName(r.ID), Secrets: map[string]string{}}
	for _, rc := range rcs {
		s.Recipes = append(s.Recipes, savedRecipe{Repo: rc.Repo, Folder: rc.Folder, Checkout: rc.Checkout, Dir: rc.Dir})
		for _, n := range rc.Needs {
			s.Secrets[n] = r.Secrets[n]
		}
	}
	return writeSaved(recipesDir(data, r.ID), s)
}

func writeSaved(dir string, s savedRecipes) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	dst := filepath.Join(dir, savedRecipesName)
	if err = os.WriteFile(dst+".new", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(dst+".new", dst)
}

func readSaved(dir string) (s savedRecipes, err error) {
	raw, err := os.ReadFile(filepath.Join(dir, savedRecipesName)) //nolint:gosec // a file of the runner's own data folder
	if err == nil {
		err = json.Unmarshal(raw, &s)
	}
	return s, err
}

// forgetRecipe takes the recipe of a run folder out of the record: its services
// are stopped.
func forgetRecipe(dir, folder string) error {
	s, err := readSaved(dir)
	if err != nil {
		return err
	}
	s.Recipes = slices.DeleteFunc(s.Recipes, func(one savedRecipe) bool { return one.Folder == folder })
	return writeSaved(dir, s)
}

// loadRecipes reads the run back; none saved is (nil, nil, nil).
func loadRecipes(data, run string) (*proto.Run, []*Recipe, error) {
	return loadRecipesIn(data, recipesDir(data, run), run)
}

// loadRecipesIn reads them from dir, where they can be after a hand-over.
func loadRecipesIn(data, dir, run string) (*proto.Run, []*Recipe, error) {
	s, err := readSaved(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read the run's saved recipes: %w", err)
	}
	r := &proto.Run{ID: run, TaskKey: s.Task, Mode: model.ModeAuto, Secrets: s.Secrets}
	rcs := make([]*Recipe, 0, len(s.Recipes))
	for _, one := range s.Recipes {
		snapshot := one.Dir
		if rel, rerr := filepath.Rel(recipesDir(data, run), one.Dir); rerr == nil && filepath.IsLocal(rel) {
			snapshot = filepath.Join(dir, rel)
		}
		rc, err := readRecipe(snapshot)
		if err != nil {
			return nil, nil, fmt.Errorf("saved recipe of %s: %w", one.Repo, err)
		}
		rc.Repo, rc.Folder, rc.Checkout = one.Repo, one.Folder, one.Checkout
		rc.Services = cmp.Or(s.Services, shortAgentName(run))
		rcs = append(rcs, rc)
	}
	return r, rcs, nil
}

// tearDownSaved stops the services of a run this process may not have
// started. When a teardown fails the file stays for the next try.
func tearDownSaved(data, run string, log *zap.Logger) error {
	dir := recipesDir(data, run)
	s, err := readSaved(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || s.Services == "" { // of an older runner
		shortNameMu.Lock()
		defer shortNameMu.Unlock()
		other, oerr := otherOfShortName(data, run)
		if oerr != nil {
			return oerr
		}
		if other != "" {
			// A record that cannot be read would keep the other run from ending.
			if _, _, err = loadRecipes(data, run); err != nil {
				return err
			}
			log.Info("another run still uses the test services", zap.String("run", run), zap.String("other", other))
			return handOver(data, run, other)
		}
	}
	if err = stopSaved(data, dir, run, log); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// tearDown stops the services of a run of this process. The snapshots go with
// them; those of a run that was written down stay after an error.
func tearDown(ctx context.Context, data string, rcs []*Recipe, r *proto.Run, vals map[string]string) error {
	err := stopServices(ctx, rcs, r, vals)
	if err != nil && r.Mode == model.ModeAuto {
		return errors.Join(err, markFailedTeardown(data, r.ID))
	}
	return errors.Join(err, os.RemoveAll(recipesDir(data, r.ID)))
}

// stopServices runs every teardown, whatever happened before (failure, cancel,
// shutdown): on a context of its own, each with its timeout. It never stops at
// an error, so one repo's teardown does not skip another's.
//
// An agent wrote in the folder, and a hook may run git there on this machine.
// So its .git is made safe first; when that cannot be done, the hook gets an
// empty IAMHERO_FOLDER.
func stopServices(ctx context.Context, rcs []*Recipe, r *proto.Run, vals map[string]string) error {
	ctx = context.WithoutCancel(ctx)
	errs := make([]error, 0, len(rcs))
	for _, rc := range rcs {
		if rc.Teardown != nil && rc.Folder != "" && r.Mode == model.ModeAuto {
			if err := makeCloneSafe(rc.Folder, rc.Checkout); err != nil {
				zap.L().Warn("the teardown runs without the run's folder", zap.String("run", r.ID), zap.Error(err))
				one := *rc
				one.Folder, rc = "", &one
			}
		}
		errs = append(errs, runHook(ctx, "teardown", rc.Teardown, teardownTimeout, rc, r, secretEnv(vals, rc)...))
	}
	return errors.Join(errs...)
}
