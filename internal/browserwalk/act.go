package browserwalk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// Usage is the list of what a walker can ask for.
const Usage = `<role> open <path>              open a page of the app, such as /today
<role> look                     the page as it is now, with a number for each thing that can be used
<role> click <number>
<role> type <number> <text>     replace what is in the field
<role> choose <number> <option> an option of a select
<role> press <key>              Enter, Escape, Tab, Backspace, ArrowDown, ArrowUp or one character
<role> size <width>             the width of the window: 390 is a phone, 1300 a desk
<role> shot                     a screenshot; the answer names the file
<role> send <method> <path> [body]  a request with the session of the role: status and body`

// settle is how long a page gets to react to a step before it is described.
const settle = 800 * time.Millisecond

var number = regexp.MustCompile(`^[1-9][0-9]{0,3}$`)

var keys = map[string]string{
	"Enter": kb.Enter, "Escape": kb.Escape, "Tab": kb.Tab, "Backspace": kb.Backspace,
	"ArrowDown": kb.ArrowDown, "ArrowUp": kb.ArrowUp,
}

// act does one request of the walker and returns the answer to it.
func (w *walk) act(args []string) (string, error) {
	if len(args) < 2 {
		return "", errors.New("usage:\n" + Usage)
	}
	s, ok := w.sessions[args[0]]
	if !ok {
		return "", fmt.Errorf("no session of the role %q", args[0])
	}
	ctx, cancel := context.WithTimeout(s.tab, w.cfg.ActionTimeout)
	defer cancel()
	verb, rest := args[1], args[2:]
	need := map[string]int{"open": 1, "look": 0, "click": 1, "type": 2, "choose": 2, "press": 1, "size": 1, "shot": 0, "send": 2}
	n, known := need[verb]
	if !known || len(rest) < n || (len(rest) > n && (verb != "send" || len(rest) > 3)) {
		return "", errors.New("usage (quote a text that has spaces):\n" + Usage)
	}
	switch verb {
	case "shot":
		return w.shot(ctx, args[0])
	case "send":
		return w.send(ctx, rest)
	}
	if err := w.step(ctx, verb, rest); err != nil {
		return "", withNotes(err, s.takeNotes())
	}
	return s.look(ctx)
}

func withNotes(err error, notes []string) error {
	if len(notes) == 0 {
		return err
	}
	return fmt.Errorf("%w\nnoticed:\n- %s", err, strings.Join(notes, "\n- "))
}

func (w *walk) step(ctx context.Context, verb string, args []string) error {
	var do chromedp.Action[chromedp.Void]
	switch verb {
	case "look":
		return nil
	case "open":
		to, err := w.address(args[0])
		if err != nil {
			return err
		}
		do = chromedp.Navigate(to)
	case "press":
		key, ok := keys[args[0]]
		if !ok {
			if len([]rune(args[0])) != 1 {
				return fmt.Errorf("no key %q", args[0])
			}
			key = args[0]
		}
		do = chromedp.KeyEvent(key)
	case "size":
		var width int64
		if _, err := fmt.Sscanf(args[0], "%d", &width); err != nil || width < 320 || width > 2560 {
			return errors.New("the width is 320 to 2560")
		}
		do = chromedp.EmulateViewport(width, 900)
	default:
		if !number.MatchString(args[0]) {
			return errors.New("name the element by its number in the last answer")
		}
		el := chromedp.CSS(`[data-qa-ref="` + args[0] + `"]`)
		switch verb {
		case "click":
			do = chromedp.Click(el, chromedp.NodeVisible)
		case "type":
			do = chromedp.Steps(chromedp.Clear(el), chromedp.SendKeys(el, args[1]))
		case "choose":
			why, err := chromedp.Run(ctx, chromedp.Evaluate[string](fmt.Sprintf(chooseJS, args[0], quote(args[1]))))
			if err == nil && why != "" {
				err = errors.New(why)
			}
			if err != nil {
				return err
			}
			do = chromedp.Sleep(0)
		}
	}
	if err := chromedp.Do(ctx, do); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%s: nothing happened in time; look again, the numbers may be old", verb)
		}
		return fmt.Errorf("%s: %w", verb, err)
	}
	return chromedp.Do(ctx, chromedp.Sleep(settle))
}

// look describes the page and what was noticed since the last answer.
func (s *session) look(ctx context.Context) (string, error) {
	raw, err := chromedp.Run(ctx, chromedp.Evaluate[json.RawMessage](lookJS))
	if err != nil {
		return "", withNotes(fmt.Errorf("read the page: %w", err), s.takeNotes())
	}
	var p struct {
		URL, Title, Text string
		Elements         []string
	}
	if err = json.Unmarshal(raw, &p); err != nil {
		return "", fmt.Errorf("read the page: %w", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "url: %s\ntitle: %s\n", p.URL, p.Title)
	if notes := s.takeNotes(); len(notes) > 0 {
		b.WriteString("noticed:\n- " + strings.Join(notes, "\n- ") + "\n")
	}
	fmt.Fprintf(&b, "\n## Text\n%s\n\n## Can be used\n%s\n", p.Text, strings.Join(p.Elements, "\n"))
	return b.String(), nil
}

func (w *walk) send(ctx context.Context, args []string) (string, error) {
	method := strings.ToUpper(args[0])
	switch method {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
	default:
		return "", fmt.Errorf("no method %q", args[0])
	}
	to, err := w.address(args[1])
	if err != nil {
		return "", err
	}
	body := ""
	if len(args) == 3 {
		body = args[2]
	}
	if method == "GET" && body != "" {
		return "", errors.New("a GET has no body")
	}
	a, err := fetch(ctx, method, to, body)
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", method, args[1], err)
	}
	return fmt.Sprintf("status: %d\nurl: %s\n\n%s\n", a.Status, a.URL, a.Body), nil
}
