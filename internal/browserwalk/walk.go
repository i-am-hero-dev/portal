// Package browserwalk keeps one headless Chromium open on a running app, with a
// session of its own per role, and does what a walker asks for: open a page, click,
// type, take a screenshot. It is the hands of an agent that has no way to the app
// itself: requests and answers are files in a folder that both of them see. The runner
// starts it inside the verify-browser image, on a network that holds only the app.
//
// It knows nothing about the app but its address and how each role signs in.
package browserwalk

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

// IdentityPath is where an app says what it was built at and who is signed in.
const IdentityPath = "/qa/identity"

// IdentitiesFile is written into Config.OutDir when every sign-in was tried.
const IdentitiesFile = "identities.json"

// StepsFile is in Config.OutDir too: how many steps of each role the browser did. It shows
// that somebody was in the app, which the walker's own word does not.
const StepsFile = "steps.json"

// Role is one account of the app: a POST to Login signs it in.
type Role struct {
	Name  string `json:"name"`
	Login string `json:"login"`
}

// SignedIn is what the app answered to one role. The body of the identity page is
// kept as it came: who started the walk reads it, and trusts nothing it lacks.
type SignedIn struct {
	Role     string `json:"role"`
	Error    string `json:"error,omitempty"` // why it is not signed in, "" = it answered
	Identity string `json:"identity,omitempty"`
}

// Config is one walk.
type Config struct {
	Base   string // the app, e.g. http://hub:3000
	Chrome string // the browser binary, "" = chromedp's lookup
	Roles  []Role
	OutDir string // identities.json; the walker does not see it
	Desk   string // requests, answers and screenshots
	// ActionTimeout bounds one request of the walker.
	ActionTimeout time.Duration
}

const (
	chromeStartWait = 90 * time.Second
	signInTimeout   = 45 * time.Second
)

// Run signs every role in, writes what the app said about each, and then serves the
// walker until ctx ends.
func Run(ctx context.Context, cfg *Config) error {
	base, err := url.Parse(cfg.Base)
	if err != nil || base.Scheme != "http" || base.Host == "" {
		return fmt.Errorf("base must be an http address, got %q", cfg.Base)
	}
	base.Path = ""
	if cfg.ActionTimeout <= 0 {
		cfg.ActionTimeout = 30 * time.Second
	}
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	// The container is the sandbox. Only the app's name resolves, addresses included,
	// so that also a redirect leads nowhere else.
	opts = append(opts, chromedp.NoSandbox, chromedp.Flag("disable-dev-shm-usage", true),
		// MacAppCodeSignClone: a Chrome on macOS that is killed leaves a copy of itself behind.
		chromedp.Flag("disable-features", "Translate,BlinkGenPropertyTrees,MacAppCodeSignClone"),
		chromedp.WSURLReadTimeout(chromeStartWait),
		chromedp.Flag("host-resolver-rules", "MAP * ~NOTFOUND , EXCLUDE "+base.Hostname()))
	if cfg.Chrome != "" {
		opts = append(opts, chromedp.ExecPath(cfg.Chrome))
	}
	actx, stop := chromedp.NewExecAllocator(ctx, opts...)
	defer stop()
	bctx, closeBrowser := chromedp.NewContext(actx)
	defer closeBrowser()
	if err = chromedp.Do(bctx); err != nil {
		return fmt.Errorf("start chrome: %w", err)
	}
	w := &walk{cfg: cfg, base: base, sessions: map[string]*session{}, steps: map[string]int{}}
	said := make([]SignedIn, 0, len(cfg.Roles))
	for _, r := range cfg.Roles {
		s, serr := w.signIn(bctx, r)
		if s != nil {
			defer s.close()
		}
		one := SignedIn{Role: r.Name}
		if serr != nil {
			one.Error = serr.Error()
		} else {
			one.Identity, w.sessions[r.Name] = s.identity, s
		}
		said = append(said, one)
	}
	if err = writeWhole(filepath.Join(cfg.OutDir, IdentitiesFile), said); err != nil {
		return err
	}
	return w.serve(ctx)
}

// writeWhole puts v there in one step: a reader never sees half of it.
func writeWhole(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode %s: %w", filepath.Base(path), err)
	}
	if err = os.WriteFile(path+".part", raw, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	return os.Rename(path+".part", path)
}

type walk struct {
	cfg      *Config
	base     *url.URL
	sessions map[string]*session
	shots    int
	steps    map[string]int // by role
}

// address is path on the app. A path that names another host is refused here; the
// network would not lead there either.
func (w *walk) address(path string) (string, error) {
	if !strings.HasPrefix(path, "/") {
		return "", fmt.Errorf("%q is no path of the app: it starts with /", path)
	}
	ref, err := url.Parse(path)
	if err != nil {
		return "", fmt.Errorf("%q is no path of the app", path)
	}
	full := w.base.ResolveReference(ref)
	if full.Host != w.base.Host || full.Scheme != w.base.Scheme {
		return "", fmt.Errorf("%q leaves the app", path)
	}
	return full.String(), nil
}
