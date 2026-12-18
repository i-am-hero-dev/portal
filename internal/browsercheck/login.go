package browsercheck

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/chromedp/chromedp"
)

// login signs the browser in before the pages are checked (HERO-306): a
// POST to LoginPost on the app, from a page of the app, so the session
// cookie it sets lands in the browser's own cookie jar, which every page
// tab shares. browsercheck knows nothing about the app: the path is one
// the app offers for a test or demo user (iamhero: POST /demo).
func login(bctx context.Context, cfg *Config) error {
	tctx, cancel := chromedp.NewContext(bctx)
	defer cancel()
	tctx, cancelT := context.WithTimeout(tctx, cfg.PageTimeout)
	defer cancelT()
	base := strings.TrimRight(cfg.Base, "/")
	if _, err := chromedp.Run(tctx, chromedp.NavigateResponse(base+"/")); err != nil {
		return fmt.Errorf("open %s before signing in: %w", base+"/", err)
	}
	js := fmt.Sprintf(`fetch(%s, {method: "POST", credentials: "include", redirect: "follow"}).then(r => ({status: r.status, url: r.url}))`, jsString(cfg.LoginPost))
	raw, err := chromedp.Run(tctx, chromedp.Evaluate[json.RawMessage](js, chromedp.EvalAwaitPromise))
	if err != nil {
		return fmt.Errorf("POST %s: %w", cfg.LoginPost, err)
	}
	var r struct {
		Status int    `json:"status"`
		URL    string `json:"url"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("POST %s: %w", cfg.LoginPost, err)
	}
	if r.Status >= 400 {
		return fmt.Errorf("POST %s answered %d: the pages would be checked signed out", cfg.LoginPost, r.Status)
	}
	return nil
}

// jsString quotes s as a JavaScript string literal (JSON is valid JS).
func jsString(s string) string {
	b, _ := json.Marshal(s) //nolint:errcheck // a string always marshals
	return string(b)
}
