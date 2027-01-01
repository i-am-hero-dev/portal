package browserwalk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// session is one role: a browser context with its own cookies, and one tab in it.
type session struct {
	tab      context.Context
	close    context.CancelFunc
	identity string
	self     account // who identity says the tab is
	strayed  bool    // the tab was another account's, and no page was opened since

	mu    sync.Mutex
	notes []string // since the last answer: dialogs, console errors, failed requests
}

const maxNotes = 20

func (s *session) note(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.notes) < maxNotes {
		s.notes = append(s.notes, cut(text, 500))
	}
}

func (s *session) takeNotes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.notes)
	s.notes = nil
	return out
}

// hear runs on the browser's own goroutine: it must not wait for the browser.
func (s *session) hear(ev any) {
	switch ev := ev.(type) {
	case *page.EventJavascriptDialogOpening:
		// A dialog stops the page until it is answered. A person who does the step
		// says yes, and the walker reads what was asked.
		s.note(fmt.Sprintf("the page asked (%s) %q and was answered yes", ev.Type, ev.Message))
		go func() {
			if _, err := chromedp.Call(s.tab, page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: true, PromptText: ev.DefaultPrompt}); err != nil && s.tab.Err() == nil {
				s.note("the dialog could not be answered: " + err.Error())
			}
		}()
	case *runtime.EventExceptionThrown:
		s.note("script error: " + (&chromedp.ExceptionError{ExceptionDetails: ev.ExceptionDetails}).Error())
	case *network.EventResponseReceived:
		// The walk asks IdentityPath itself: that is nothing that the app did.
		if ev.Response != nil && ev.Response.Status >= 400 && !strings.HasSuffix(ev.Response.URL, IdentityPath) {
			s.note(fmt.Sprintf("%d %s", ev.Response.Status, ev.Response.URL))
		}
	}
}

// signIn opens a browser context for the role, signs it in and asks the app who it is.
func (w *walk) signIn(bctx context.Context, r Role) (*session, error) {
	s := &session{}
	s.tab, s.close = chromedp.NewContext(bctx, chromedp.WithNewBrowserContext(), chromedp.WithListener(s.hear))
	ctx, cancel := context.WithTimeout(s.tab, signInTimeout)
	defer cancel()
	login, err := w.address(r.Login)
	if err != nil {
		return s, err
	}
	// The first use of the tab decides how long it lives, so it is not under the timeout.
	if err = chromedp.Do(s.tab, chromedp.EmulateViewport(1300, 900)); err != nil {
		return s, fmt.Errorf("open a tab: %w", err)
	}
	if _, err = chromedp.Run(ctx, chromedp.NavigateResponse(w.base.String()+"/")); err != nil {
		return s, fmt.Errorf("open the app: %w", err)
	}
	in, err := fetch(ctx, "POST", login, "")
	if err != nil {
		return s, fmt.Errorf("POST %s: %w", r.Login, err)
	}
	if in.Status >= 400 {
		return s, fmt.Errorf("POST %s answered %d", r.Login, in.Status)
	}
	who, err := fetch(ctx, "GET", w.base.String()+IdentityPath, "")
	switch {
	case err != nil:
		return s, fmt.Errorf("GET %s: %w", IdentityPath, err)
	case who.Redirected:
		return s, errors.New("GET " + IdentityPath + " was sent on to another page: the role is not signed in")
	case who.Status != 200:
		return s, fmt.Errorf("GET %s answered %d", IdentityPath, who.Status)
	}
	s.identity, s.self = who.Body, accountOf(who.Body)
	// fetch leaves the tab where it was: without this the first look is at the page
	// that a visitor sees.
	landing := in.URL
	if landing == login || !strings.HasPrefix(landing, w.base.String()+"/") {
		landing = w.base.String() + "/"
	}
	if _, err = chromedp.Run(ctx, chromedp.NavigateResponse(landing)); err != nil {
		return s, fmt.Errorf("open the app as the role: %w", err)
	}
	s.takeNotes()
	return s, nil
}

// account is who the app says a tab is.
type account struct {
	User string `json:"user"`
	Role string `json:"role"`
}

// accountOf is empty for a body that says nothing; checkIdentities refuses such a walk.
func accountOf(body string) account {
	var a account
	if err := json.Unmarshal([]byte(body), &a); err != nil {
		return account{}
	}
	return a
}

// answer of a request that a page of the app made.
type answer struct {
	Status     int    `json:"status"`
	Redirected bool   `json:"redirected"`
	URL        string `json:"url"`
	Body       string `json:"body"`
}

// fetch makes the page of ctx send a request with the cookies of its session.
func fetch(ctx context.Context, method, url, body string) (answer, error) {
	raw, err := chromedp.Run(ctx, chromedp.Evaluate[json.RawMessage](
		fmt.Sprintf(fetchJS, quote(method), quote(url), quote(body)), chromedp.EvalAwaitPromise))
	if err != nil {
		return answer{}, err
	}
	var a answer
	if err = json.Unmarshal(raw, &a); err != nil {
		return answer{}, fmt.Errorf("read the answer: %w", err)
	}
	return a, nil
}

// quote is s as a JavaScript string: JSON is valid there.
func quote(s string) string {
	b, _ := json.Marshal(s) //nolint:errcheck // a string always marshals
	return string(b)
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
