package browsercheck

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// viewHeight is the viewport height; the screenshot is the full page.
const viewHeight = 900

// events collects what the page reports while it loads: console errors,
// uncaught exceptions and 5xx responses. The listener runs on chromedp's
// goroutine, hence the mutex.
type events struct {
	mu       sync.Mutex
	problems []Problem
}

func (e *events) add(p Problem) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.problems) < 20 { // a broken page can log thousands
		e.problems = append(e.problems, p)
	}
}

func (e *events) listen(ev any) {
	switch ev := ev.(type) {
	case *runtime.EventExceptionThrown:
		e.add(Problem{Kind: "console", Detail: "uncaught: " + (&chromedp.ExceptionError{ExceptionDetails: ev.ExceptionDetails}).Error()})
	case *runtime.EventConsoleAPICalled:
		if ev.Type == runtime.ConsoleAPICalledTypeError {
			e.add(Problem{Kind: "console", Detail: "console.error: " + consoleArgs(ev.Args)})
		}
	case *network.EventResponseReceived:
		if ev.Response != nil && ev.Response.Status >= 500 {
			e.add(Problem{Kind: "http", Detail: fmt.Sprintf("%d %s", ev.Response.Status, ev.Response.URL)})
		}
	}
}

func (e *events) list() []Problem {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Problem(nil), e.problems...)
}

func consoleArgs(args []*runtime.RemoteObject) string {
	parts := make([]string, 0, len(args))
	for _, a := range args {
		switch {
		case len(a.Value) > 0:
			parts = append(parts, strings.Trim(string(a.Value), `"`))
		case a.Description != "":
			parts = append(parts, a.Description)
		}
	}
	return strings.Join(parts, " ")
}

// checkView opens one page in its own tab at one width and theme and returns
// what is wrong with it. A page that does not load is one "load" problem.
func checkView(bctx context.Context, cfg *Config, axe string, v *View) []Problem {
	var ev events
	tctx, cancel := chromedp.NewContext(bctx, chromedp.WithListener(ev.listen))
	defer cancel()
	tctx, cancelT := context.WithTimeout(tctx, cfg.PageTimeout)
	defer cancelT()
	mobile := func(p *emulation.SetDeviceMetricsOverrideParams, t *emulation.SetTouchEmulationEnabledParams) {
		p.Mobile = v.Width < 768
		t.Enabled = v.Width < 768
	}
	err := chromedp.Do(tctx,
		chromedp.EmulateViewport(int64(v.Width), viewHeight, mobile),
		chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
			_, err := cdp.Call(ctx, t, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{
				Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: v.Theme}},
			})
			return err
		}),
	)
	var resp *network.Response
	if err == nil {
		resp, err = chromedp.Run(tctx, chromedp.NavigateResponse(strings.TrimRight(cfg.Base, "/")+v.Path))
	}
	if err != nil {
		v.Screenshot = ""
		return append(ev.list(), Problem{Kind: "load", Detail: err.Error()})
	}
	var out []Problem
	// The page itself answering 4xx/5xx is a finding; its error page is
	// not checked further (a 5xx is already in the events).
	html := resp != nil && strings.HasPrefix(resp.MimeType, "text/html")
	switch {
	case resp != nil && resp.Status >= 400 && resp.Status < 500:
		out = append(out, Problem{Kind: "http", Detail: fmt.Sprintf("the page answered %d", resp.Status)})
	case resp != nil && resp.Status >= 500:
	case !html:
		out = append(out, Problem{Kind: "load", Detail: "not an HTML page: " + resp.MimeType})
	default:
		out = append(out, layoutProblems(tctx, v.Width)...)
		if axe != "" {
			out = append(out, axeProblems(tctx, axe)...)
		}
	}
	if png, err := chromedp.Run(tctx, chromedp.FullScreenshot(100)); err == nil {
		if werr := os.WriteFile(v.Screenshot, png, 0o600); werr != nil {
			out = append(out, Problem{Kind: "load", Detail: "save screenshot: " + werr.Error()})
		}
	} else {
		v.Screenshot = ""
		out = append(out, Problem{Kind: "load", Detail: "screenshot: " + err.Error()})
	}
	// Events last: by now the page has loaded and run its scripts.
	return append(ev.list(), out...)
}

// layoutProblems: sideways scroll and small touch targets (layoutJS).
func layoutProblems(ctx context.Context, width int) []Problem {
	min := 24
	if width < 768 {
		min = 44
	}
	raw, err := chromedp.Run(ctx, chromedp.Evaluate[json.RawMessage](fmt.Sprintf(layoutJS, min)))
	if err != nil {
		return []Problem{{Kind: "load", Detail: "layout check: " + err.Error()}}
	}
	var r struct {
		ScrollWidth int      `json:"scrollWidth"`
		ClientWidth int      `json:"clientWidth"`
		Small       []string `json:"small"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return []Problem{{Kind: "load", Detail: "layout check: " + err.Error()}}
	}
	var out []Problem
	if r.ScrollWidth > r.ClientWidth {
		out = append(out, Problem{Kind: "scroll", Detail: fmt.Sprintf("page is %dpx wide in a %dpx window: it scrolls sideways", r.ScrollWidth, r.ClientWidth)})
	}
	for _, s := range r.Small {
		out = append(out, Problem{Kind: "target", Detail: fmt.Sprintf("%s (under %dpx)", s, min)})
	}
	return out
}

// axeProblems runs axe-core and reports serious and critical violations.
func axeProblems(ctx context.Context, axe string) []Problem {
	raw, err := chromedp.Run(ctx, chromedp.Evaluate[json.RawMessage](axe+";"+axeRunJS, chromedp.EvalAwaitPromise))
	if err != nil {
		return []Problem{{Kind: "axe", Detail: "axe did not run: " + err.Error()}}
	}
	var vs []struct {
		ID     string   `json:"id"`
		Help   string   `json:"help"`
		Impact string   `json:"impact"`
		Nodes  []string `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &vs); err != nil {
		return []Problem{{Kind: "axe", Detail: "axe result: " + err.Error()}}
	}
	out := make([]Problem, 0, len(vs))
	for _, x := range vs {
		out = append(out, Problem{Kind: "axe", Detail: fmt.Sprintf("%s (%s): %s — %s", x.ID, x.Impact, x.Help, strings.Join(x.Nodes, ", "))})
	}
	return out
}
