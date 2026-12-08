// Package browsercheck opens the pages of a running web app in headless
// Chrome over CDP and checks what a reviewer would otherwise check by hand
// (HERO-303): no sideways scroll on a phone, touch targets big enough, no
// console errors or 5xx, axe-core accessibility rules, in light and dark,
// with a screenshot of each. It knows nothing about the app: it gets a base
// URL and page paths, so any repo can be checked the same way. The runner
// runs it inside the isolated verify-browser container.
package browsercheck

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

// Config is one check run.
type Config struct {
	// Base is the app's address, e.g. http://app:3000.
	Base string
	// Pages are paths under Base ("/", "/today").
	Pages []string
	// Widths in CSS pixels; default 390 (phone) and 1300 (desktop).
	Widths []int
	// Themes: "light", "dark"; default both. Set through the
	// prefers-color-scheme media feature, the one every app can follow.
	Themes []string
	// OutDir gets the screenshots.
	OutDir string
	// Axe is the path of axe.min.js; empty = no axe rules.
	Axe string
	// Chrome is the browser binary; empty = chromedp's default lookup.
	Chrome string
	// PageTimeout bounds one page load and its checks.
	PageTimeout time.Duration
	// LoginPost is a path the app signs a test user in with (POST, sets
	// the session cookie) before the pages are checked; "" = signed out
	// (HERO-306).
	LoginPost string
}

// Problem is one finding on one page view.
type Problem struct {
	Kind   string `json:"kind"` // scroll, target, console, http, axe, load
	Detail string `json:"detail"`
}

// View is one page at one width in one theme.
type View struct {
	Path       string    `json:"path"`
	Width      int       `json:"width"`
	Theme      string    `json:"theme"`
	Screenshot string    `json:"screenshot,omitempty"`
	Problems   []Problem `json:"problems,omitempty"`
}

// Result is the whole run; Pass when no view has a problem.
type Result struct {
	Pass  bool   `json:"pass"`
	Views []View `json:"views"`
}

func (c *Config) defaults() error {
	if len(c.Widths) == 0 {
		c.Widths = []int{390, 1300}
	}
	if len(c.Themes) == 0 {
		c.Themes = []string{"light", "dark"}
	}
	if len(c.Pages) == 0 {
		c.Pages = []string{"/"}
	}
	if c.PageTimeout <= 0 {
		c.PageTimeout = 45 * time.Second
	}
	u, err := url.Parse(c.Base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("base must be an http(s) address, got %q", c.Base)
	}
	for _, t := range c.Themes {
		if t != "light" && t != "dark" {
			return fmt.Errorf("theme %q: light or dark", t)
		}
	}
	for _, p := range c.Pages {
		if !strings.HasPrefix(p, "/") {
			return fmt.Errorf("page %q must start with /", p)
		}
	}
	return os.MkdirAll(c.OutDir, 0o750)
}

// Run checks every page × width × theme. An error means the check itself
// could not run (no browser); findings on pages are in the Result.
func Run(ctx context.Context, cfg *Config) (Result, error) {
	if err := cfg.defaults(); err != nil {
		return Result{}, err
	}
	var axe string
	if cfg.Axe != "" {
		b, err := os.ReadFile(cfg.Axe)
		if err != nil {
			return Result{}, fmt.Errorf("read axe: %w", err)
		}
		axe = string(b)
	}
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	// In a container Chrome runs as a plain user without a sandbox of its
	// own; the container is the sandbox.
	opts = append(opts, chromedp.NoSandbox, chromedp.Flag("disable-dev-shm-usage", true))
	if cfg.Chrome != "" {
		opts = append(opts, chromedp.ExecPath(cfg.Chrome))
	}
	actx, cancel := chromedp.NewExecAllocator(ctx, opts...)
	defer cancel()
	bctx, cancelB := chromedp.NewContext(actx)
	defer cancelB()
	if err := chromedp.Do(bctx); err != nil {
		return Result{}, fmt.Errorf("start chrome: %w", err)
	}
	res := Result{Pass: true}
	if cfg.LoginPost != "" {
		if err := login(bctx, cfg); err != nil {
			// Signed-out pages would only show the login page: say why instead.
			res.Pass = false
			res.Views = append(res.Views, View{Path: cfg.LoginPost, Problems: []Problem{{Kind: "login", Detail: err.Error()}}})
			return res, nil
		}
	}
	for _, p := range cfg.Pages {
		for _, w := range cfg.Widths {
			for _, th := range cfg.Themes {
				v := View{Path: p, Width: w, Theme: th,
					Screenshot: filepath.Join(cfg.OutDir, shotName(p, w, th))}
				v.Problems = checkView(bctx, cfg, axe, &v)
				if len(v.Problems) > 0 {
					res.Pass = false
				}
				res.Views = append(res.Views, v)
			}
		}
	}
	return res, nil
}

// shotName: "/" at 390 light → "root-390-light.png".
func shotName(path string, w int, theme string) string {
	n := strings.Trim(path, "/")
	if n == "" {
		n = "root"
	}
	n = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return '_'
	}, n)
	return fmt.Sprintf("%s-%d-%s.png", n, w, theme)
}
