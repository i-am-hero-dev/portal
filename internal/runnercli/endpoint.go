package runnercli

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// HostEndpoint is this machine's own model endpoint (cerber base URL +
// client key): used for an auto run when its project has none (HERO-158).
// It lives in the keychain like the runner token (a 0600 file on Linux or
// with IAMHERO_RUNNER_TOKEN_FILE set), never in the config file.
type HostEndpoint struct {
	Base string
	Key  string
	// local is set only for the endpoint read from this machine.
	local bool
}

// endpointKeyRe is what a client key may look like (it reaches the
// security tool, so nothing else is accepted).
var endpointKeyRe = regexp.MustCompile(`^[A-Za-z0-9_.\-]{8,500}$`)

// ErrNoEndpoint: neither the project nor this machine has an endpoint.
var ErrNoEndpoint = errors.New("no model endpoint")

// endpointBaseRe is what a base URL may contain: it is stored next to the
// key in one keychain line (space-separated) and goes through `security -i`,
// so no spaces, quotes, backslashes or control characters (HERO-158 review).
var endpointBaseRe = regexp.MustCompile(`^[A-Za-z0-9:/._~%\-\[\]]{1,300}$`)

// CheckEndpointBase checks a base URL from anywhere (CLI or the hub).
func CheckEndpointBase(base string) error {
	u, err := url.Parse(base)
	if !endpointBaseRe.MatchString(base) || err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && (u.Scheme != "http" || u.Hostname() != "localhost")) {
		return fmt.Errorf("base must be an https URL without spaces, quotes or a query, got %q", base)
	}
	return nil
}

func checkEndpoint(e HostEndpoint) error {
	if err := CheckEndpointBase(e.Base); err != nil {
		return err
	}
	if !endpointKeyRe.MatchString(e.Key) {
		return errors.New("the key must be 8 to 500 letters, digits, '.', '_' or '-'")
	}
	return nil
}

// LoadHostEndpoint reads this machine's endpoint (ErrNoEndpoint if none).
func LoadHostEndpoint() (HostEndpoint, error) {
	raw, err := endpointGet()
	if err != nil || raw == "" {
		return HostEndpoint{}, ErrNoEndpoint
	}
	base, key, ok := strings.Cut(strings.TrimSpace(raw), " ")
	if !ok {
		return HostEndpoint{}, ErrNoEndpoint
	}
	ep := HostEndpoint{Base: base, Key: key, local: true}
	if err := checkEndpoint(ep); err != nil {
		return HostEndpoint{}, err
	}
	return ep, nil
}

// SetHostEndpoint stores base and the key read from r (one line: the key
// never goes on a command line).
func SetHostEndpoint(w io.Writer, base string, r io.Reader) error {
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read key: %w", err)
	}
	e := HostEndpoint{Base: strings.TrimRight(strings.TrimSpace(base), "/"), Key: strings.TrimSpace(line)}
	if err := checkEndpoint(e); err != nil {
		return err
	}
	if err := endpointSet(e.Base + " " + e.Key); err != nil {
		return err
	}
	fmt.Fprintf(w, "model endpoint of this machine: %s (key ••••%s)\n", e.Base, e.Key[len(e.Key)-4:])
	return nil
}

// ClearHostEndpoint removes this machine's endpoint.
func ClearHostEndpoint() error { return endpointDelete() }

const endpointAccount = "endpoint"

func endpointFile() (string, error) {
	if p := os.Getenv("IAMHERO_RUNNER_TOKEN_FILE"); p != "" {
		return p + ".endpoint", nil
	}
	p, err := ConfigPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), "runner.endpoint"), nil
}

func useKeychain() bool {
	if os.Getenv("IAMHERO_RUNNER_TOKEN_FILE") != "" {
		return false
	}
	_, err := exec.LookPath("security")
	return err == nil
}

func endpointGet() (string, error) {
	if useKeychain() {
		out, err := exec.Command("security", "find-generic-password", "-s", keychainService, "-a", endpointAccount, "-w").Output()
		return strings.TrimSpace(string(out)), err
	}
	p, err := endpointFile()
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(p) //nolint:gosec // our own config path
	return string(raw), err
}

// endpointSet writes the value through `security -i` on stdin, never argv.
func endpointSet(v string) error {
	if useKeychain() {
		cmd := exec.Command("security", "-i")
		cmd.Stdin = strings.NewReader(fmt.Sprintf("add-generic-password -U -s %s -a %s -l \"iamhero runner model endpoint\" -w \"%s\"\n", keychainService, endpointAccount, v))
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("keychain: %w: %s", err, strings.TrimSpace(stderr.String()))
		}
		return nil
	}
	p, err := endpointFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(v+"\n"), 0o600)
}

func endpointDelete() error {
	if useKeychain() {
		return exec.Command("security", "delete-generic-password", "-s", keychainService, "-a", endpointAccount).Run()
	}
	p, err := endpointFile()
	if err != nil {
		return err
	}
	return os.Remove(p)
}
