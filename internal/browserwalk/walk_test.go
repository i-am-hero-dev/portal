package browserwalk

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func chromeOrSkip(t *testing.T) string {
	t.Helper()
	for _, p := range []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	p, err := exec.LookPath("chromium")
	if err != nil {
		t.Skip("no Chrome or Chromium here")
	}
	return p
}

// shop is a small app with accounts, as the walker of any project meets one.
func shop(t *testing.T) *httptest.Server {
	t.Helper()
	var visits atomic.Int32
	mux := http.NewServeMux()
	who := func(r *http.Request) string {
		c, err := r.Cookie("who")
		if err != nil {
			return ""
		}
		return c.Value
	}
	mux.HandleFunc("POST /in", func(w http.ResponseWriter, r *http.Request) {
		as := r.URL.Query().Get("as")
		if as == "nobody" {
			http.Error(w, "no such account", http.StatusNotFound)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "who", Value: as, Path: "/", HttpOnly: true})
		if as == "quiet" { // signs in without sending anywhere
			return
		}
		http.Redirect(w, r, "/home", http.StatusSeeOther)
	})
	mux.HandleFunc("GET "+IdentityPath, func(w http.ResponseWriter, r *http.Request) {
		if who(r) == "lost" {
			http.Redirect(w, r, "/home", http.StatusSeeOther)
			return
		}
		_, _ = fmt.Fprintf(w, `{"commit":"c","user":%q,"role":%q}`, who(r), who(r))
	})
	mux.HandleFunc("GET /away", func(w http.ResponseWriter, r *http.Request) {
		_, port, _ := strings.Cut(r.Host, ":")
		http.Redirect(w, r, "http://"+r.URL.Query().Get("host")+":"+port+"/home", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `<!doctype html><title>Shop</title><h1>Hello %s</h1><p id=n>visit %d</p>
<label>Name <input id=name></label><select aria-label="Size"><option>Small</option><option>Large</option></select>
<button onclick="if (confirm('Sure?')) document.querySelector('h1').textContent = 'Saved ' + document.querySelector('#name').value + ' ' + document.querySelector('select').value">Save</button>`, who(r), visits.Add(1))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

type walker struct {
	t    *testing.T
	desk string
	out  string
}

// start runs a walk until the test ends and waits for the identities.
func start(t *testing.T, base string, roles ...Role) (*walker, []SignedIn) {
	t.Helper()
	w := &walker{t: t, desk: t.TempDir(), out: t.TempDir()}
	require.NoError(t, MakeDesk(w.desk))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	cfg := &Config{Base: base, Chrome: chromeOrSkip(t), Roles: roles, OutDir: w.out, Desk: w.desk, ActionTimeout: 10 * time.Second}
	go func() { done <- Run(ctx, cfg) }()
	t.Cleanup(func() { cancel(); assert.NoError(t, <-done) })
	var said []SignedIn
	require.Eventually(t, func() bool {
		raw, err := os.ReadFile(filepath.Join(w.out, IdentitiesFile))
		return err == nil && json.Unmarshal(raw, &said) == nil
	}, 2*time.Minute, 50*time.Millisecond)
	return w, said
}

// ask calls the program of the walker, as its shell does.
func (w *walker) ask(ok bool, args ...string) string {
	w.t.Helper()
	out, err := exec.Command(filepath.Join(w.desk, ScriptName), args...).CombinedOutput()
	assert.Equal(w.t, ok, err == nil, "%v: %s", args, out)
	return string(out)
}

// numberOf is the number of the element whose line has the text.
func numberOf(t *testing.T, page, text string) string {
	t.Helper()
	for line := range strings.Lines(page) {
		if n, rest, ok := strings.Cut(line, " "); ok && number.MatchString(n) && strings.Contains(rest, text) {
			return n
		}
	}
	t.Fatalf("no element %q in:\n%s", text, page)
	return ""
}

func TestWalk_EachRoleHasItsOwnSession(t *testing.T) {
	w, said := start(t, shop(t).URL, Role{"owner", "/in?as=owner"}, Role{"member", "/in?as=member"})
	require.Len(t, said, 2)
	assert.JSONEq(t, `{"commit":"c","user":"owner","role":"owner"}`, said[0].Identity)
	assert.JSONEq(t, `{"commit":"c","user":"member","role":"member"}`, said[1].Identity)

	// No open first: the tab already shows what the signed-in role sees.
	assert.Contains(t, w.ask(true, "owner", "look"), "Hello owner")
	page := w.ask(true, "member", "look")
	assert.Contains(t, page, "Hello member")
	assert.Contains(t, w.ask(true, "owner", "look"), "Hello owner", "the other role did not sign this one out")

	w.ask(true, "member", "type", numberOf(t, page, "Name"), `two words "and" $quotes`)
	w.ask(true, "member", "choose", numberOf(t, page, "Size"), "Large")
	page = w.ask(true, "member", "click", numberOf(t, page, "Save"))
	assert.Contains(t, page, `Saved two words "and" $quotes Large`)
	assert.Contains(t, page, `"Sure?" and was answered yes`)

	shot := w.ask(true, "member", "shot")
	png, err := os.ReadFile(filepath.Join(w.desk, "shots", "001-member.png"))
	require.NoError(t, err, shot)
	assert.Equal(t, "\x89PNG", string(png[:4]))
	assert.Contains(t, w.ask(true, "owner", "send", "GET", IdentityPath), "status: 200")
	w.ask(false, "member", "open", "nowhere")
	steps, err := os.ReadFile(filepath.Join(w.out, StepsFile))
	require.NoError(t, err)
	assert.JSONEq(t, `{"owner":3,"member":5}`, string(steps), "only what worked counts")
}

func TestWalk_NothingButTheApp(t *testing.T) {
	srv := shop(t)
	w, _ := start(t, srv.URL, Role{"owner", "/in?as=owner"})
	port := srv.URL[strings.LastIndex(srv.URL, ":"):]
	for _, path := range []string{"http://localhost" + port + "/", "//localhost" + port + "/", "javascript:alert(1)", "file:///etc/passwd", "today"} {
		w.ask(false, "owner", "open", path)
	}
	assert.Contains(t, w.ask(true, "owner", "open", `/\localhost`+port+"/"), "url: "+srv.URL+"/", "a backslash is part of the path")
	for _, host := range []string{"localhost", "127.0.0.2", "[::1]", "2130706433"} {
		page := w.ask(host == "2130706433", "owner", "open", "/away?host="+host)
		assert.Equal(t, host == "2130706433", strings.Contains(page, "Hello"), "a redirect to %s: %s", host, page) // the last one is the app itself
	}
	w.ask(false, "guest", "look")
	assert.Contains(t, w.ask(false, "owner", "dance"), "usage")
	assert.Contains(t, w.ask(true, "owner", "open", "/home"), "Hello owner", "it goes on after a refusal")
}

func TestWalk_ARoleThatIsNotSignedIn(t *testing.T) {
	w, said := start(t, shop(t).URL, Role{"owner", "/in?as=owner"}, Role{"boss", "/in?as=nobody"}, Role{"ghost", "/in?as=lost"})
	require.Len(t, said, 3)
	assert.Empty(t, said[0].Error)
	assert.Equal(t, "POST /in?as=nobody answered 404", said[1].Error)
	assert.Contains(t, said[2].Error, "not signed in")
	assert.Empty(t, said[1].Identity+said[2].Identity)
	w.ask(false, "boss", "look")
}

func TestDesk_ALinkLeadsNowhere(t *testing.T) {
	desk, secret := t.TempDir(), filepath.Join(t.TempDir(), "secret")
	require.NoError(t, MakeDesk(desk))
	require.NoError(t, os.WriteFile(secret, []byte("owner\x00look\x00"), 0o600))
	require.NoError(t, os.Symlink(secret, filepath.Join(desk, askDir, "1-1")))
	require.NoError(t, os.WriteFile(filepath.Join(desk, askDir, "2-1"), []byte("owner\x00look\x00"), 0o600))
	root, err := os.OpenRoot(desk)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })
	ids, err := asked(root)
	require.NoError(t, err)
	assert.Equal(t, []string{"2-1"}, ids)
	args, err := readAsk(root, askDir+"/2-1")
	require.NoError(t, err)
	assert.Equal(t, []string{"owner", "look"}, args)
	_, err = readAsk(root, askDir+"/1-1")
	assert.Error(t, err)
}
