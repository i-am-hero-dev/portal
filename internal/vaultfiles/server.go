package vaultfiles

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/vaultfiles/push"
	"iamhero.dev/pkg/vaultlink"
)

// Server answers /f/<token>, /v/<session>/<name> and /healthz.
type Server struct {
	cfg     Config
	vaultID string
	keys    *keyset
	sess    sessions
	spent   spent
	usage   *usageQueue
	notes   *noteIndex     // file names for [[wikilinks]] in md previews
	push    *push.Receiver // nil unless push is turned on
	log     *zap.Logger
	now     func() time.Time
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /f/{token}", s.link)
	mux.HandleFunc("GET /v/{session}/{rest...}", s.view)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	if s.push != nil {
		s.push.Register(mux)
	}
	return mux
}

// link spends a hub-signed link and redirects to a viewing session. Codes
// match the hub's own one-time links: bad/unknown/other vault → 404,
// expired → 403, already used → 410.
func (s *Server) link(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	ip := s.clientIP(r)
	c, err := vaultlink.Verify(r.PathValue("token"), s.keys.get(), s.vaultID, now)
	status := http.StatusFound
	switch {
	case errors.Is(err, vaultlink.ErrExpired):
		status = http.StatusForbidden
	case err != nil:
		status = http.StatusNotFound
	case !s.spent.use(c.JTI, time.Unix(c.Exp, 0), now):
		status = http.StatusGone
	}
	logAt := s.log.Info
	if c.JTI == "" { // not a valid link: anyone can send these, keep the log quiet
		logAt = s.log.Debug
	}
	logAt("link", zap.Int("status", status), zap.String("ip", ip), zap.String("path", c.Path), zap.String("task", c.Task), zap.String("ua", r.UserAgent()))
	if c.JTI != "" { // verified links only: claims of a bad token are not trusted
		s.usage.add(&Use{JTI: c.JTI, Path: c.Path, Task: c.Task, User: c.User, IP: ip, UA: r.UserAgent(), Status: status, At: now})
	}
	if status != http.StatusFound {
		http.Error(w, linkMessage(status), status)
		return
	}
	target := "/v/" + s.sess.make(scopeFor(c.Path), ip, now) + "/" + url.PathEscape(path.Base(c.Path))
	if r.URL.Query().Get("raw") == "1" {
		target += "?raw=1"
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, target, http.StatusFound) //nolint:gosec // target is a local /v/ path built here, never taken from the request
}

func linkMessage(status int) string {
	switch status {
	case http.StatusForbidden:
		return "link expired; open it again from the task"
	case http.StatusGone:
		return "link was already used; open it again from the task"
	default:
		return "link is not valid for this vault"
	}
}

// view serves the file of a valid session. Not counted, no state. A file
// session serves its one file whatever the last segment says; a folder
// session (an HTML page) serves <folder>/<rest>, so the page's relative
// images, styles and scripts load (HERO-124).
func (s *Server) view(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	scope, exp, ok := s.sess.check(r.PathValue("session"), ip, s.now())
	if !ok {
		http.Error(w, "viewing session expired or opened from another network; open the link again from the task", http.StatusForbidden)
		return
	}
	p, ok := resolve(scope, r.PathValue("rest"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.serveFile(w, r, p, viewer{ip: ip, exp: exp})
}

// viewer is who opened the current page and until when: wikilink sessions
// minted while rendering a note are bound to the same IP and end with it.
type viewer struct {
	ip  string
	exp int64
}

// Session scopes: "f:<path>" one file, "d:<folder>" a folder and below.
const (
	scopeFile = "f:"
	scopeDir  = "d:"
)

// scopeFor: an HTML page outside the vault root opens its folder, so its
// relative files load; everything else (and a page in the root, which would
// otherwise open the whole vault) opens only itself.
func scopeFor(p string) string {
	ext := strings.ToLower(path.Ext(p))
	if dir := path.Dir(p); (ext == ".html" || ext == ".htm") && dir != "." {
		return scopeDir + dir
	}
	return scopeFile + p
}

// resolve turns a session scope and the URL tail into the vault path to
// serve. The joined path goes through CleanPath again in serveFile, and
// path.Clean here keeps "a/../.." from climbing out of the folder.
func resolve(scope, rest string) (string, bool) {
	if p, ok := strings.CutPrefix(scope, scopeFile); ok {
		return p, true
	}
	dir, ok := strings.CutPrefix(scope, scopeDir)
	if !ok || rest == "" {
		return "", false
	}
	p := path.Clean(dir + "/" + rest)
	if !strings.HasPrefix(p, dir+"/") {
		return "", false
	}
	return p, true
}

// clientIP is the TCP peer, or the last X-Forwarded-For hop when the peer
// is a trusted proxy (the last hop is the one that proxy added itself).
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer := net.ParseIP(host)
	xff := r.Header.Get("X-Forwarded-For")
	if peer == nil || xff == "" || !s.trusted(peer) {
		return host
	}
	hops := strings.Split(xff, ",")
	if ip := net.ParseIP(strings.TrimSpace(hops[len(hops)-1])); ip != nil {
		return ip.String()
	}
	return host
}

func (s *Server) trusted(ip net.IP) bool {
	for _, n := range s.cfg.TrustedProxies {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
