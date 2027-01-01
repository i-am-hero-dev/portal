package browserwalk

import (
	"context"
	"fmt"
	"net/http"

	"github.com/chromedp/chromedp"
)

// credit counts a step that worked for the role, or says why it does not count. A step
// counts only while the tab is the account of the sign-in, and shows its pages.
func (w *walk) credit(role, verb string) (why string, err error) {
	s := w.sessions[role]
	same, err := w.stillSelf(s)
	if err != nil { // the page may be on its way to another one
		_ = chromedp.Do(s.tab, chromedp.Sleep(settle))
		same, err = w.stillSelf(s)
	}
	switch {
	case err != nil:
		return "the app could not be asked who the browser is signed in as: " + err.Error(), nil
	case !same:
		s.strayed = true
		return "the browser is no longer signed in as its account; sign it in again and open a page", nil
	case s.strayed && verb != "open":
		return "the page may be of another account; open a page of the app", nil
	}
	s.strayed = false
	w.steps[role]++
	return "", writeWhole(w.stepsFile(), w.steps)
}

// stillSelf asks the app whether the tab is signed in as the account it was opened for.
// The error: the app did not say.
func (w *walk) stillSelf(s *session) (bool, error) {
	ctx, cancel := context.WithTimeout(s.tab, w.cfg.ActionTimeout)
	defer cancel()
	who, err := fetch(ctx, "GET", w.base.String()+IdentityPath, "")
	switch {
	case err != nil:
		return false, err
	case who.Status >= http.StatusInternalServerError:
		return false, fmt.Errorf("GET %s answered %d", IdentityPath, who.Status)
	}
	return !who.Redirected && who.Status == http.StatusOK && accountOf(who.Body) == s.self, nil
}
