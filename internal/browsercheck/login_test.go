package browsercheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// signedIn serves /private only with the cookie POST /login sets (HERO-306).
func signedIn() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(head + `<h1>Home</h1></main></body></html>`)) })
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "s", Value: "ok", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode}) //nolint:gosec // G124: a plain-http test server, Secure would drop the cookie
		http.Redirect(w, r, "/private", http.StatusSeeOther)
	})
	mux.HandleFunc("/private", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("s"); err != nil || c.Value != "ok" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(head + `<h1>Sign in</h1></main></body></html>`))
			return
		}
		_, _ = w.Write([]byte(head + `<h1>Private</h1></main></body></html>`))
	})
	return mux
}

func TestRun_LoginPostSignsTheBrowserIn(t *testing.T) {
	chrome := chromeOrSkip(t)
	srv := httptest.NewServer(signedIn())
	t.Cleanup(srv.Close)
	cfg := &Config{Base: srv.URL, Pages: []string{"/private"}, Widths: []int{390}, Themes: []string{"light"}, OutDir: t.TempDir(), Chrome: chrome}

	out, err := Run(context.Background(), cfg)
	require.NoError(t, err)
	require.False(t, out.Pass, "signed out: /private answers 401")

	cfg.LoginPost = "/login"
	in, err := Run(context.Background(), cfg)
	require.NoError(t, err)
	require.True(t, in.Pass, "signed in through POST /login: %+v", in.Views)

	cfg.LoginPost = "/nope"
	bad, err := Run(context.Background(), cfg)
	require.NoError(t, err)
	require.False(t, bad.Pass)
	require.Equal(t, "login", bad.Views[0].Problems[0].Kind)
	require.Contains(t, bad.Views[0].Problems[0].Detail, "answered 404")
}
