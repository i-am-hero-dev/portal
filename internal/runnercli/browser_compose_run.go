package runnercli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"iamhero.dev/internal/browsercheck"
)

// composeUp brings the repo's compose project up under the override. The
// compose file is the default branch's copy (the agent cannot loosen it);
// relative paths in it resolve against the run folder (--project-directory),
// whose bind paths are checked for links first. --env-file /dev/null: the
// run folder's .env is the agent's and must not feed ${VAR} (HERO-329).
func (v *verifier) composeUp(ctx context.Context, p *VerifyPlan, name string, mocks *checkMocks) (appUp, error) {
	up := noApp()
	if p.Checkout == "" {
		return up, fmt.Errorf("verify browser compose needs a clone of the run")
	}
	base, err := p.Ref, error(nil)
	if base == "" {
		base, err = defaultBranch(ctx, p.Checkout)
	}
	if err != nil {
		return up, err
	}
	data, ok := gitShow(ctx, p.Checkout, base, p.Browser.Compose)
	if !ok {
		return up, fmt.Errorf("verify browser: %s is not in the repo at %s", p.Browser.Compose, base)
	}
	info, err := checkCompose(data)
	if err != nil {
		return up, err
	}
	if !containsString(info.Services, p.Browser.Service) {
		return up, fmt.Errorf("verify browser: service %q is not in %s", p.Browser.Service, p.Browser.Compose)
	}
	if err = checkBindSources(p.Folder, info.Paths); err != nil {
		return up, err
	}
	dir, err := os.MkdirTemp(v.CacheDir, "compose-")
	if err != nil {
		return up, err
	}
	// Until compose is up the folder is all there is to clean; the caller
	// calls up.cleanup on every return, errors included.
	up.cleanup = func() { _ = os.RemoveAll(dir) }
	files := []string{filepath.Join(dir, "compose.yaml"), filepath.Join(dir, "override.yaml")}
	if err = os.WriteFile(files[0], data, 0o600); err != nil { //nolint:gosec // G703: a temp folder of the runner's own
		return up, err
	}
	if err = os.WriteFile(files[1], []byte(composeOverride(info, p.Browser.Memory, name+"_"+browserNetwork, mocks)), 0o600); err != nil {
		return up, err
	}
	compose := make([]string, 0, 16)
	compose = append(compose, "compose", "--env-file", "/dev/null", "-p", name, "--project-directory", p.Folder, "-f", files[0], "-f", files[1])
	up.cleanup = func() {
		cctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_, _, _ = v.dockerRun(cctx, append(compose, "down", "-v", "--remove-orphans")...)
		_, _, _ = v.dockerRun(cctx, "network", "rm", name+"_"+browserNetwork)
		_ = os.RemoveAll(dir)
	}
	if err = createNetwork(ctx, v.dockerRun, name+"_"+browserNetwork, addressesToAvoid(ctx, v.Avoid...)); err != nil {
		return up, err
	}
	out, code, err := v.dockerRun(ctx, append(compose, "up", "-d", "--build")...)
	if err != nil {
		return up, fmt.Errorf("compose up: %w", err)
	}
	up.logs = v.logsOf(append(compose, "logs", "--no-color", "--tail", "60", p.Browser.Service)...)
	if code != 0 {
		// A build or start that fails is the agent's code failing: the
		// caller turns this into a finding with the compose output.
		return up, &startFailed{out: out}
	}
	up.network, up.host = name+"_"+browserNetwork, p.Browser.Service
	return up, nil
}

// startFailed: the app could not be built or started (the agent's to fix).
type startFailed struct{ out string }

func (e *startFailed) Error() string { return "the app did not start:\n" + tail(e.out, 3000) }

// readFindings turns result.json into one line per distinct finding, so the
// same problem at two widths and two themes is not told four times.
func readFindings(path string) ([]string, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: the runner's own output folder
	if err != nil {
		return nil, fmt.Errorf("browser check wrote no result: %w", err)
	}
	var res browsercheck.Result
	if err := json.Unmarshal(b, &res); err != nil {
		return nil, fmt.Errorf("browser check result: %w", err)
	}
	seen := map[string][]string{}
	var order []string
	for _, vw := range res.Views {
		for _, pr := range vw.Problems {
			key := vw.Path + " " + pr.Kind + ": " + pr.Detail
			if _, ok := seen[key]; !ok {
				order = append(order, key)
			}
			if vw.Width > 0 {
				seen[key] = append(seen[key], fmt.Sprintf("%d %s", vw.Width, vw.Theme))
			}
		}
	}
	out := make([]string, 0, len(order))
	for _, k := range order {
		if w := seen[k]; len(w) > 0 && len(w) < 4 {
			k += " [" + strings.Join(w, ", ") + "]"
		}
		out = append(out, k)
	}
	return out, nil
}

// shotsIn lists the screenshots of one check, sorted.
func shotsIn(dir string) []string {
	m, _ := filepath.Glob(filepath.Join(dir, "*.png"))
	sort.Strings(m)
	return m
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
