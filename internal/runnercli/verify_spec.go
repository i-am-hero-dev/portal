package runnercli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// VerifySpec is the verify: block of .iamhero/run.yaml (HERO-285): what the
// runner checks after the agent stops, before the branch is pushed. It is
// read from the default-branch snapshot like the rest of the recipe, so an
// agent that edits .iamhero/ in its run folder cannot weaken its own check.
type VerifySpec struct {
	// Template names a built-in command set (go, node, python); empty = the
	// repo's commands only. "none" switches verify off for the repo.
	Template string `yaml:"template"`
	// Where runs the commands: "container" (default, --network none) or
	// "host". Host runs the agent's code with the runner's own rights, so it
	// is an explicit choice of the repo owner, never a default.
	Where string `yaml:"where"`
	// Image is the container image; empty = the template's image.
	Image string `yaml:"image"`
	// Generate runs first; whatever it changes is committed by the runner
	// (generated code the agent cannot produce in its sandbox, e.g. templ).
	Generate []string `yaml:"generate"`
	// Commands are added after the template's commands.
	Commands []string `yaml:"commands"`
	// MaxTries caps agent attempts (the first one included).
	MaxTries int           `yaml:"max_tries"`
	Timeout  time.Duration `yaml:"timeout"`
	// Protect lists files (paths from the repo root) that configure the
	// checks themselves, e.g. .golangci.yml: verify is red while the agent's
	// copy differs from the default branch, so it cannot weaken its own check.
	Protect []string `yaml:"protect"`
	// Browser brings the app up and checks its pages in the standard
	// browser image (HERO-303); nil = no browser check.
	Browser *BrowserSpec `yaml:"browser"`
}

// Verify places.
const (
	WhereContainer = "container"
	WhereHost      = "host"
)

const (
	defaultMaxTries      = 6
	defaultVerifyTimeout = 15 * time.Minute
)

// stackFiles maps a marker file at the repo root to a template, in order.
var stackFiles = []struct{ file, template string }{
	{"go.mod", "go"}, {"package.json", "node"}, {"pyproject.toml", "python"},
}

// VerifyPlan is what verify does for one repo folder.
type VerifyPlan struct {
	Folder string
	// Checkout is the owner's checkout the clone was made from (for
	// makeCloneSafe before the runner commits generated files).
	Checkout string
	// Ref is where the compose file is read from; "" = the default branch of Checkout,
	// so that an agent's branch cannot loosen it. The walk of a finished epic names its commit.
	Ref      string
	Template string // the template used, "" for none
	Version  int    // its version on the hub (0 = none)
	Own      bool   // the owner's own template, not a built-in
	Level    string // shared, private or project (HERO-286)
	Source   string // why: "run.yaml" or the marker file
	Origin   string // where the template list came from: hub, cache or built-in
	Where    string
	Image    string
	Generate []string
	Commands []string
	MaxTries int
	Timeout  time.Duration
	Protect  []string
	Browser  *BrowserSpec // nil = no browser check (HERO-303)
	// OutDir is the run's result folder, given to a skill's check
	// read-only at $HERO_OUT (HERO-314); "" for a repo's own verify.
	OutDir string
	// TierTests tells the commands who runs the tests of the change: none (the
	// task's tier needs no tests), command (the agent runs the tier's own) or
	// "" (the tier does not say, or the hub is older).
	TierTests string
}

// envTierTests carries VerifyPlan.TierTests into every verify command.
const envTierTests = "IAMHERO_TIER_TESTS"

// Label is how the run log names the plan: "template go (go.mod)".
func (p *VerifyPlan) Label() string {
	if p.Template == "" {
		return "own commands (" + p.Source + ")"
	}
	who := ""
	switch {
	case p.Level != "":
		who = ", " + p.Level
	case p.Own:
		who = ", yours"
	}
	if p.Origin != "" && p.Origin != "hub" {
		who += ", " + p.Origin
	}
	return fmt.Sprintf("template %s@v%d (%s%s)", p.Template, p.Version, p.Source, who)
}

// planVerify resolves the verify plan of a repo folder from its recipe (nil
// when the repo has none) and the files in the folder. A nil plan means
// nothing to verify (no recipe verify block and no known stack, or "none").
func planVerify(rc *Recipe, folder string, tpls templateSet) (*VerifyPlan, error) {
	var spec VerifySpec
	if rc != nil && rc.Verify != nil {
		spec = *rc.Verify
	}
	p := &VerifyPlan{
		Folder: folder, Template: spec.Template, Source: "run.yaml", Where: spec.Where, Image: spec.Image,
		Generate: spec.Generate, MaxTries: spec.MaxTries, Timeout: spec.Timeout, Protect: spec.Protect,
	}
	if spec.Browser != nil {
		b := *spec.Browser // the recipe is shared between runs: fill a copy
		p.Browser = &b
	}
	if p.Template == "none" {
		return nil, nil //nolint:nilnil // verify switched off by the repo owner
	}
	if p.Template == "" && (rc == nil || rc.Verify == nil) {
		p.Template, p.Source = detectStack(folder)
		if p.Template == "" {
			return nil, nil //nolint:nilnil // unknown stack and no recipe: nothing to run
		}
	}
	if p.Template != "" {
		t, ok := tpls.find(p.Template)
		if !ok {
			return nil, fmt.Errorf("verify: unknown template %q", p.Template)
		}
		p.Version, p.Own, p.Origin, p.Level = t.Version, t.Own, tpls.Origin, t.Level
		p.Commands = append(p.Commands, t.Commands...)
		if p.Image == "" {
			p.Image = t.Image
		}
	}
	p.Commands = append(p.Commands, spec.Commands...)
	if len(p.Commands) == 0 && len(p.Generate) == 0 && p.Browser == nil {
		return nil, nil //nolint:nilnil // an empty verify block
	}
	return p, p.fill()
}

// fill sets defaults and refuses what cannot run.
func (p *VerifyPlan) fill() error {
	switch p.Where {
	case "":
		p.Where = WhereContainer
	case WhereContainer, WhereHost:
	default:
		return fmt.Errorf("verify: where must be container or host, not %q", p.Where)
	}
	if p.Where == WhereContainer && p.Image == "" {
		return fmt.Errorf("verify: where container needs an image")
	}
	if p.MaxTries <= 0 {
		p.MaxTries = defaultMaxTries
	}
	if p.Timeout <= 0 {
		p.Timeout = defaultVerifyTimeout
	}
	for _, f := range p.Protect {
		if !validProtectPath(f) {
			return fmt.Errorf("verify: protect path %q must be a plain path from the repo root", f)
		}
	}
	if p.Browser != nil {
		return p.Browser.fill()
	}
	return nil
}

// detectStack picks a template from marker files at the folder root.
func detectStack(folder string) (template, marker string) {
	for _, s := range stackFiles {
		fi, err := os.Lstat(filepath.Join(folder, s.file)) //nolint:gosec // G703: a fixed file name in the run folder
		if err == nil && fi.Mode().IsRegular() {
			return s.template, s.file
		}
	}
	return "", ""
}

// withTagTemplate applies the task's template: tag (HERO-286, set by the
// owner; the hub refuses any other): the tag's template replaces the
// repo's verify commands, while protect, max_tries and timeout of the
// default-branch recipe still hold.
func withTagTemplate(rc *Recipe, name string) *Recipe {
	if name == "" {
		return rc
	}
	out := &Recipe{}
	if rc != nil {
		cp := *rc
		out = &cp
	}
	spec := VerifySpec{Template: name}
	if rc != nil && rc.Verify != nil {
		spec.Protect, spec.MaxTries, spec.Timeout = rc.Verify.Protect, rc.Verify.MaxTries, rc.Verify.Timeout
		spec.Browser = rc.Verify.Browser // how the app starts is the repo's, not the template's
	}
	out.Verify = &spec
	return out
}

// checkTagStack refuses a tag template that does not fit the repo: a
// built-in stack template (go, node, python) needs its marker file at the
// repo root. Caught before the agent runs, so a wrong tag costs nothing.
// Own templates have no marker and are not checked.
func checkTagStack(name, folder string) error {
	for _, s := range stackFiles {
		if s.template != name {
			continue
		}
		if _, err := os.Lstat(filepath.Join(folder, s.file)); err == nil { //nolint:gosec // G703: a fixed file name in the run folder
			return nil
		}
		have, marker := detectStack(folder)
		if have == "" {
			return fmt.Errorf("template:%s expects %s at the root of %s, which has none", name, s.file, filepath.Base(folder))
		}
		return fmt.Errorf("template:%s expects %s, but %s looks like %s (%s): fix the task's template: tag", name, s.file, filepath.Base(folder), have, marker)
	}
	return nil
}

// projectOfKey is the project key of a task key (the part before the dash).
func projectOfKey(taskKey string) string {
	p, _, _ := strings.Cut(taskKey, "-")
	return p
}
