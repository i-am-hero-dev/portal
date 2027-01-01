package runnercli

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// BrowserSpec is the browser: block inside verify: of .iamhero/run.yaml
// (HERO-303): how to bring the repo's app up so the standard browser image
// (iamhero/verify-browser) can check its pages. Like the rest of the
// recipe it is read from the default-branch snapshot, so an agent cannot
// change how its own work is checked.
//
// Exactly one of Start and Compose:
//   - Start is one command run in the repo's verify image (the same image
//     and mounts as the verify commands) that serves the app on Port;
//   - Compose names the repo's own compose file. It is used only when named
//     here, never guessed, and runs under the runner's security override
//     (internal network, no published ports, nothing from the host outside
//     the repo, no secrets; see checkCompose).
type BrowserSpec struct {
	Start   string `yaml:"start"`
	Compose string `yaml:"compose"`
	// Build makes the app of a commit without its tests, after verify.generate and in the
	// verify image: the walk of a finished epic starts the app this way.
	Build []string `yaml:"build"`
	// Service is the compose service the browser opens (compose only).
	Service string `yaml:"service"`
	// Port the app listens on inside its container.
	Port int `yaml:"port"`
	// Ready is the path polled until it answers below 500; default "/".
	Ready string `yaml:"ready"`
	// Pages to check; default "/".
	Pages []string `yaml:"pages"`
	// Timeout bounds the whole browser check, start included; default 10m.
	Timeout time.Duration `yaml:"timeout"`
	// Memory for the app's container or each compose service; default 4G.
	Memory string `yaml:"memory"`
	// Login signs a test user in before the pages are checked (HERO-306):
	// Post is a path of the app that sets the session cookie (iamhero:
	// /demo). Nil = the pages are checked signed out.
	Login *BrowserLogin `yaml:"login"`
	// Mocks is a folder of the repo with mockapot stubs (HERO-307): the app
	// reaches external APIs through mockapot in proxy mode; "" = external
	// calls just fail on the closed network.
	Mocks string `yaml:"mocks"`
}

// BrowserLogin is the browser check's sign-in step.
type BrowserLogin struct {
	Post string `yaml:"post"`
}

const (
	defaultBrowserTimeout = 10 * time.Minute
	defaultBrowserMemory  = "4G"
	// BrowserImage is the standard browser image, the same for every repo.
	BrowserImage = "iamhero/verify-browser:2" // :2 has -login-post (HERO-306)
)

var (
	serviceNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	memoryRe      = regexp.MustCompile(`^[1-9][0-9]{0,4}[MG]$`)
	pagePathRe    = regexp.MustCompile(`^/[A-Za-z0-9._~!$&'()*+,;=:@/%?-]*$`)
)

// fill sets the defaults and refuses a block that cannot run.
func (b *BrowserSpec) fill() error {
	b.Start = strings.TrimSpace(b.Start)
	switch {
	case b.Start == "" && b.Compose == "":
		return fmt.Errorf("verify browser: give start (a command that serves the app) or compose (the repo's compose file)")
	case b.Start != "" && b.Compose != "":
		return fmt.Errorf("verify browser: start or compose, not both")
	}
	if b.Compose != "" {
		if !validProtectPath(b.Compose) {
			return fmt.Errorf("verify browser: compose %q must be a plain path from the repo root", b.Compose)
		}
		if !serviceNameRe.MatchString(b.Service) {
			return fmt.Errorf("verify browser: compose needs service, the one the browser opens (got %q)", b.Service)
		}
	}
	if b.Mocks != "" && !validProtectPath(strings.TrimSuffix(b.Mocks, "/")) {
		return fmt.Errorf("verify browser: mocks %q must be a folder path from the repo root", b.Mocks)
	}
	b.Mocks = strings.TrimSuffix(b.Mocks, "/")
	if b.Port < 1 || b.Port > 65535 {
		return fmt.Errorf("verify browser: port %d: the port the app listens on", b.Port)
	}
	if b.Ready == "" {
		b.Ready = "/"
	}
	if len(b.Pages) == 0 {
		b.Pages = []string{"/"}
	}
	paths := append([]string{b.Ready}, b.Pages...)
	if b.Login != nil {
		if b.Login.Post == "" {
			return fmt.Errorf("verify browser: login needs post, the path that signs the test user in")
		}
		paths = append(paths, b.Login.Post)
	}
	for _, p := range paths {
		if !pagePathRe.MatchString(p) {
			return fmt.Errorf("verify browser: page %q must be a path starting with /", p)
		}
	}
	if b.Timeout <= 0 {
		b.Timeout = defaultBrowserTimeout
	}
	if b.Memory == "" {
		b.Memory = defaultBrowserMemory
	}
	if !memoryRe.MatchString(b.Memory) {
		return fmt.Errorf("verify browser: memory %q: a size such as 512M or 4G", b.Memory)
	}
	return nil
}
