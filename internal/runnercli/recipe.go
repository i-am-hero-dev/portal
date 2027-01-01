package runnercli

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// RecipeDir is the folder of a repo's run recipe (HERO-163): run.yaml and
// the scripts its hooks call, committed and reviewed with the code.
const RecipeDir = ".iamhero"

// Hook is one recipe step: a shell command and its timeout.
type Hook struct {
	Run     string        `yaml:"run"`
	Timeout time.Duration `yaml:"timeout"`
}

// Recipe is .iamhero/run.yaml. Hooks run on the host from the snapshot
// folder (cwd), never from the agent-writable run folder; IAMHERO_FOLDER
// points at the run folder for what setup must put there.
type Recipe struct {
	Setup    *Hook `yaml:"setup"`
	Check    *Hook `yaml:"check"`
	Teardown *Hook `yaml:"teardown"`
	// Needs names the run secrets the hooks and the agent get as environment
	// variables for this run (HERO-166). Names only, never values. In
	// run.yaml an item is a name, or {name: X, agent: true} to give the
	// agent the secret as well (HERO-263); the agent gets none otherwise.
	// Needs and AgentNeeds are filled from RawNeeds when the recipe is read.
	Needs      []string    `yaml:"-"`
	AgentNeeds []string    `yaml:"-"`
	RawNeeds   []needEntry `yaml:"needs"`
	// Verify is what the runner checks after the agent, before the push
	// (HERO-285); see VerifySpec.
	Verify *VerifySpec `yaml:"verify"`
	// MCP and Settings are for the agent of an auto run (HERO-169).
	MCP      map[string]RecipeMCP `yaml:"mcp"`
	Settings map[string]any       `yaml:"settings"`
	// Dir is the snapshot folder; Repo and Folder the run folder it is for,
	// Checkout what that is a clone of.
	Dir, Repo, Folder, Checkout string `yaml:"-"`
	// Services is the IAMHERO_RUN of the hooks when setup ran in an earlier
	// process; empty is the name of today (agentName).
	Services string `yaml:"-"`
}

// Default hook timeouts when run.yaml names none.
const (
	setupTimeout    = 10 * time.Minute
	checkTimeout    = 2 * time.Minute
	teardownTimeout = 5 * time.Minute
	maxRecipeBytes  = 10 << 20 // a recipe folder bigger than this is refused
)

// snapshotRecipe copies .iamhero/ of the default branch's commit (as the
// checkout knows it; never the run's branch) into dst, read-only. The
// agent can rewrite .iamhero/ in its run folder; that copy is never read.
// No .iamhero/run.yaml on the default branch = no recipe (nil, nil).
func snapshotRecipe(ctx context.Context, checkout, dst string) (*Recipe, error) {
	base, err := defaultBranch(ctx, checkout)
	if err != nil {
		return nil, err
	}
	if _, cerr := Git(ctx, checkout, "cat-file", "-e", base+":"+RecipeDir+"/run.yaml"); cerr != nil {
		return nil, nil //nolint:nilnil,nilerr // "not in the commit" means no recipe, a normal answer
	}
	// Bounded: a recipe folder with a huge file must not fill the runner's
	// memory before untar can count it. A little over the cap lets untar
	// still give the "over N MB" message.
	out, err := gitBytes(ctx, checkout, maxRecipeBytes+(1<<20), "archive", "--format=tar", base, RecipeDir)
	if errors.Is(err, errOutputTooLarge) {
		return nil, fmt.Errorf("the recipe folder is over %d MB", maxRecipeBytes>>20)
	}
	if err != nil {
		return nil, fmt.Errorf("archive the recipe: %w", err)
	}
	if err = untar(out, dst); err != nil {
		return nil, err
	}
	return readRecipe(filepath.Join(dst, RecipeDir))
}

// readRecipe reads run.yaml of the snapshot in dir.
func readRecipe(dir string) (*Recipe, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "run.yaml")) //nolint:gosec // our own snapshot
	if err != nil {
		return nil, fmt.Errorf("read run.yaml: %w", err)
	}
	var rc Recipe
	if err := yaml.Unmarshal(raw, &rc); err != nil {
		return nil, fmt.Errorf("%s/run.yaml: %w", RecipeDir, err)
	}
	rc.Needs, rc.AgentNeeds = splitNeeds(rc.RawNeeds)
	if err := checkNeeds(rc.Needs); err != nil {
		return nil, fmt.Errorf("%s/run.yaml: %w", RecipeDir, err)
	}
	rc.Dir = dir
	return &rc, nil
}

// untar writes regular files and folders of a git archive under dst,
// read-only; links and paths leaving dst are refused.
func untar(data []byte, dst string) error {
	if len(data) > maxRecipeBytes {
		return fmt.Errorf("the recipe folder is over %d MB", maxRecipeBytes>>20)
	}
	tr := tar.NewReader(bytes.NewReader(data))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read the recipe archive: %w", err)
		}
		name := filepath.Clean(h.Name)
		if name == "pax_global_header" || h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if filepath.IsAbs(name) || strings.HasPrefix(name, "..") {
			return fmt.Errorf("recipe path %q leaves the snapshot", h.Name)
		}
		p := filepath.Join(dst, name)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(p, 0o700); err != nil { //nolint:gosec // G703: p is checked to stay under dst above
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil { //nolint:gosec // G703: p is checked to stay under dst above
				return err
			}
			mode := os.FileMode(0o400)
			if h.Mode&0o111 != 0 {
				mode = 0o500 // scripts stay runnable, never writable
			}
			b, rerr := io.ReadAll(io.LimitReader(tr, maxRecipeBytes))
			if rerr != nil {
				return rerr
			}
			if err := os.WriteFile(p, b, mode); err != nil { //nolint:gosec // G703: p is checked to stay under dst above
				return err
			}
		default:
			return fmt.Errorf("recipe entry %q is not a file or folder", h.Name)
		}
	}
}
