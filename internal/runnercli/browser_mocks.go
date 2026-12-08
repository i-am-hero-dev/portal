package runnercli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// External APIs of the app under check (HERO-307). The check network has
// no way out, so a call to Stripe or Google just fails. With
// verify.browser.mocks the runner starts mockapot (it is in the browser
// image) on the check network as "mocks", in proxy mode: the app gets
// HTTPS_PROXY to it and trusts its CA, and mockapot answers from the stubs
// in that folder of the repo. A request no stub answers gets mockapot's
// 404 and is a finding, so the agent adds the stub or fixes the call.
//
// The stubs come from the default branch, like the recipe and the compose
// file: an agent cannot add a stub that hides its own broken call.

const (
	mocksAlias = "mocks"
	mocksPort  = 8080
	// mocksCAPath is where the app sees mockapot's CA certificate.
	mocksCAPath = "/iamhero-mocks-ca.pem"
	// mocksService is mockapot's service in a compose check's override.
	mocksService = "iamhero-mocks"
)

// checkMocks is a prepared stubs folder with its CA.
type checkMocks struct {
	Dir       string // host folder mounted at /mocks
	Container string // the running mockapot's container name
}

// prepareMocks exports the stubs folder of the default branch into the
// runner's cache and has mockapot make its CA there, with no network.
// Nil when the plan names no mocks.
func (v *verifier) prepareMocks(ctx context.Context, p *VerifyPlan, name string) (*checkMocks, error) {
	if p.Browser.Mocks == "" {
		return nil, nil //nolint:nilnil // no mocks asked for
	}
	src := p.Checkout
	if src == "" {
		src = p.Folder
	}
	base, err := defaultBranch(ctx, src)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(v.CacheDir, "browser-mocks", name)
	if err = os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	// The tree of <base>:<mocks> becomes the folder's root.
	cmd := exec.CommandContext(ctx, "sh", "-c", `git -C "$1" archive "$2:$3" | tar -x -C "$4"`, "sh", src, base, p.Browser.Mocks, dir) //nolint:gosec // fixed script, checked path
	if out, cerr := cmd.CombinedOutput(); cerr != nil {
		return nil, fmt.Errorf("verify browser: mocks %s is not a folder on the default branch: %s", p.Browser.Mocks, strings.TrimSpace(string(out)))
	}
	// mockapot makes ca/ca.pem on its first start in proxy mode; started
	// once here with no network, so the CA exists before the app starts.
	script := fmt.Sprintf("mockapot -dir /mocks -proxy -addr 127.0.0.1:%d & i=0; while [ ! -f /mocks/ca/ca.pem ] && [ $i -lt 100 ]; do sleep 0.1; i=$((i+1)); done; kill $! 2>/dev/null; true", mocksPort)
	out, code, err := v.dockerRun(ctx, "run", "--rm", "--network", "none", "-u", hostUser(), "-v", dir+":/mocks", "--entrypoint", "sh", BrowserImage, "-c", script)
	if err != nil || code != 0 {
		return nil, fmt.Errorf("mockapot CA: %v %s", err, tail(out, 300))
	}
	if _, err = os.Stat(filepath.Join(dir, "ca", "ca.pem")); err != nil {
		return nil, fmt.Errorf("mockapot made no CA in %s", dir)
	}
	return &checkMocks{Dir: dir, Container: name + "-mocks"}, nil
}

// mocksEnv is what the app gets: the proxy (common spellings), the hosts
// that bypass it, and the CA for Go, Node and Python.
func mocksEnv(noProxy string) []string {
	proxy := fmt.Sprintf("http://%s:%d", mocksAlias, mocksPort)
	return []string{
		"HTTPS_PROXY=" + proxy, "https_proxy=" + proxy, "HTTP_PROXY=" + proxy, "http_proxy=" + proxy,
		"NO_PROXY=" + noProxy, "no_proxy=" + noProxy,
		"SSL_CERT_FILE=" + mocksCAPath, "NODE_EXTRA_CA_CERTS=" + mocksCAPath, "REQUESTS_CA_BUNDLE=" + mocksCAPath,
	}
}

// mocksRunArgs starts mockapot on the check network (start mode).
func (m *checkMocks) runArgs(network string) []string {
	return []string{"run", "-d", "--name", m.Container, "--network", network, "--network-alias", mocksAlias,
		"-u", hostUser(), "--memory", "512m", "-v", m.Dir + ":/mocks", "--entrypoint", "mockapot", BrowserImage,
		"-dir", "/mocks", "-proxy", "-addr", "0.0.0.0:" + strconv.Itoa(mocksPort)}
}

// composeMocks is the override's part for mockapot: its service, and the
// proxy environment and CA mount for every service of the repo.
func (m *checkMocks) composeMocks(services []string) (perService, service string) {
	noProxy := strings.Join(append(append([]string{}, services...), "localhost", "127.0.0.1", mocksAlias), ",")
	var b strings.Builder
	b.WriteString("    environment:\n")
	for _, kv := range mocksEnv(noProxy) {
		k, val, _ := strings.Cut(kv, "=")
		fmt.Fprintf(&b, "      %s: %q\n", k, val)
	}
	fmt.Fprintf(&b, "    volumes:\n      - %q\n", m.Dir+"/ca/ca.pem:"+mocksCAPath+":ro")
	svc := fmt.Sprintf("  %s:\n    image: %s\n    container_name: %s\n    entrypoint: [\"mockapot\"]\n    command: [\"-dir\", \"/mocks\", \"-proxy\", \"-addr\", \"0.0.0.0:%d\"]\n    user: %q\n    mem_limit: 512m\n    volumes:\n      - %q\n    networks:\n      %s:\n        aliases: [%s]\n",
		mocksService, BrowserImage, m.Container, mocksPort, hostUser(), m.Dir+":/mocks", browserNetwork, mocksAlias)
	return b.String(), svc
}

// unmatched lists the requests no stub answered, one finding each
// (method, scheme, host, path; repeats once).
func (v *verifier) unmatched(ctx context.Context, m *checkMocks, mocksDir string) []string {
	if m == nil {
		return nil
	}
	out, code, err := v.dockerRun(ctx, "exec", m.Container, "wget", "-qO-", fmt.Sprintf("http://127.0.0.1:%d/__admin/requests/unmatched", mocksPort))
	if err != nil || code != 0 {
		return []string{"(mocks) could not read mockapot's journal: " + strings.TrimSpace(tail(out, 200))}
	}
	var res struct {
		Requests []struct {
			Method  string `json:"method"`
			URI     string `json:"uri"`
			Host    string `json:"host"`
			Proxied string `json:"proxied"`
		} `json:"requests"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		return []string{"(mocks) mockapot's journal: " + err.Error()}
	}
	seen := map[string]bool{}
	var found []string
	for _, r := range res.Requests {
		scheme := r.Proxied
		if scheme == "" {
			scheme = "http"
		}
		path, _, _ := strings.Cut(r.URI, "?")
		key := r.Method + " " + scheme + "://" + r.Host + path
		if !seen[key] {
			seen[key] = true
			found = append(found, "(mocks) no stub for "+key+": add one under "+mocksDir+" (mockapot mappings) or do not call it")
		}
	}
	sort.Strings(found)
	return found
}

// hostUser is the runner's uid:gid: files in the mounted folders stay the
// runner's own.
func hostUser() string { return strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid()) }
