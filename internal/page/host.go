package page

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/limiter"
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
)

// Source is what the pages host needs from the service; a small interface so
// the security tests run without a database.
type Source interface {
	BySlug(ctx context.Context, slug string) (*Page, error)
	Bytes(ctx context.Context, p *Page) ([]byte, error)
}

// HostConfig says which host serves pages and which origins may frame them.
type HostConfig struct {
	// Host is the pages host name without port, e.g. iamhero.page.
	Host string
	// PagesOrigin and HubOrigin are scheme://host[:port] of the pages site and
	// of the hub; they go into frame-ancestors and the wrapper's links.
	PagesOrigin string
	HubOrigin   string
	// AbuseContact is the address public pages tell visitors to report abuse to.
	AbuseContact string
	// OnlyKind limits the host to one kind of page (KindQuestions or
	// KindPublic); "" serves both, as before a public site of its own existed.
	// A path of the other kind answers 404 here.
	OnlyKind string
	// PublicRedirectTo, on a host that serves only task pages, is the origin
	// of the public site: an old /p/<slug> link on this host is redirected
	// there with the slug unchanged, so links already shared keep working.
	PublicRedirectTo string
}

// hostRouter answers every request that arrives on the pages host and nothing
// else. It runs before every hub middleware (sessions, CSRF, first-visit
// cookies, the hub's own security headers) and never calls Next for the pages
// host, so a hub route cannot answer there and the hub's cookie machinery
// cannot set a cookie there. The pages host knows no user.
type hostRouter struct {
	cfg HostConfig
	src Source
	csp string
	log *zap.Logger
}

// Mount registers the pages host on app. Call it before every other
// middleware. Requests for other hosts pass through untouched.
func Mount(app *fiber.App, cfg HostConfig, src Source, log *zap.Logger) {
	h := &hostRouter{cfg: cfg, src: src, csp: Policy(cfg.HubOrigin, cfg.PagesOrigin), log: log}
	onPagesHost := func(c fiber.Ctx) bool { return requestHost(c) == cfg.Host }
	// A light per-IP brake: a page view is one request, so a person never
	// comes near it, while a loop guessing slugs does. Next skips it for the
	// hub host.
	app.Use(limiter.New(limiter.Config{
		Next: func(c fiber.Ctx) bool { return !onPagesHost(c) },
		Max:  120, Expiration: time.Minute,
		KeyGenerator: func(c fiber.Ctx) string { return c.IP() },
		LimitReached: func(c fiber.Ctx) error { return h.plain(c, fiber.StatusTooManyRequests, "slow down") },
	}))
	app.Use(func(c fiber.Ctx) error {
		if !onPagesHost(c) {
			return c.Next()
		}
		return h.serve(c)
	})
}

// requestHost reads the Host header itself, not c.Hostname(): Fiber derives
// that from X-Forwarded-Host when the proxy is trusted, and a header the
// visitor can influence must not decide which site answers.
func requestHost(c fiber.Ctx) string {
	host := strings.ToLower(strings.TrimSpace(c.Get(fiber.HeaderHost)))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	// "iamhero.page." is the same host as "iamhero.page", with or without a port.
	return strings.TrimSuffix(host, ".")
}

// serve answers one request on the pages host.
func (h *hostRouter) serve(c fiber.Ctx) error {
	if c.Method() != fiber.MethodGet && c.Method() != fiber.MethodHead {
		c.Set(fiber.HeaderAllow, "GET, HEAD")
		return h.plain(c, fiber.StatusMethodNotAllowed, "method not allowed")
	}
	kind, slug, ok := pageSlug(c.Path())
	if !ok {
		return h.notFound(c)
	}
	if h.cfg.OnlyKind != "" && kind != h.cfg.OnlyKind {
		return h.otherKind(c, kind, slug)
	}
	p, err := h.src.BySlug(c.Context(), slug)
	// A slug answers only under the prefix of its own kind: a task page is
	// not reachable as /p/<slug> and a public page not as /q/<slug>.
	if errors.Is(err, ErrNotFound) || (err == nil && p.Kind != kind) {
		return h.notFound(c)
	}
	if err != nil {
		logctx.L(c.Context(), h.log).Error("pages host: look up page", zap.Error(err))
		return h.plain(c, fiber.StatusInternalServerError, "something went wrong")
	}
	// ?v= is for task pages; on a public address it means nothing.
	if kind == KindQuestions {
		if p, err = p.atQuery(c.Query("v")); err != nil {
			return h.plain(c, fiber.StatusNotFound, err.Error())
		}
	}
	// Opened in a tab, either kind is shown in the wrapper: the strip is ours
	// and the page sits in a frame that cannot navigate the tab.
	if opensInTab(c) {
		return h.wrapper(c, p)
	}
	// The cheap check first: a revalidation must not read up to 15 MB from
	// the store only to answer 304.
	etag := `"` + p.SHA256 + `"`
	setBaseHeaders(c, h.csp)
	c.Set("ETag", etag)
	cacheControl := "private, no-cache"
	if p.SHA256 != "" && c.Query("sha") == p.SHA256 {
		cacheControl = "private, max-age=3600, immutable"
	}
	c.Set("Cache-Control", cacheControl)
	c.Set("Vary", "Sec-Fetch-Dest")
	if c.Get("If-None-Match") == etag {
		return c.SendStatus(fiber.StatusNotModified)
	}
	data, err := h.src.Bytes(c.Context(), p)
	if err != nil {
		logctx.L(c.Context(), h.log).Error("pages host: read page bytes", zap.String("page", p.ID.Hex()), zap.Error(err))
		return h.plain(c, fiber.StatusInternalServerError, "something went wrong")
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return c.Send(data)
}

// frameMark is the query that says "this request is the wrapper's own frame".
// Browsers that send no Sec-Fetch-Dest (old Safari) cannot tell a tab from a
// frame by header, so the wrapper's frame and the hub's embeds ask for the
// page with it and everything else that wants HTML gets the wrapper.
const frameMark = "frame=1"

func frameQuery(p *Page) string {
	q := "?" + frameMark
	if p.Old {
		q += "&v=" + strconv.Itoa(p.Version)
	}
	if p.SHA256 != "" {
		q += "&sha=" + p.SHA256
	}
	return q
}

// opensInTab says whether the request is a visitor opening the address in a
// tab, which gets the wrapper. A browser that sends Sec-Fetch-Dest decides by
// it alone, so the mark cannot be used to strip the banner there. Without the
// header, a request that asks for HTML and does not carry the mark is a tab;
// anything else (a script, curl, a frame with the mark) gets the raw page, as
// before.
func opensInTab(c fiber.Ctx) bool {
	if dest := c.Get("Sec-Fetch-Dest"); dest != "" {
		return dest == "document"
	}
	if c.Query("frame") == "1" {
		return false
	}
	return strings.Contains(strings.ToLower(c.Get(fiber.HeaderAccept)), "text/html")
}

// otherKind answers a path of the kind this host does not serve. A public
// page path on the task pages host is redirected to the public site (308, the
// method and the slug stay); it is not looked up first, so the redirect tells
// nothing about whether the page exists, the public site answers that. Every
// other case is a plain 404.
func (h *hostRouter) otherKind(c fiber.Ctx, kind, slug string) error {
	if kind == KindPublic && h.cfg.PublicRedirectTo != "" {
		setBaseHeaders(c, notFoundCSP)
		c.Set("Cache-Control", "public, max-age=3600")
		return c.Redirect().Status(fiber.StatusPermanentRedirect).To(h.cfg.PublicRedirectTo + "/p/" + slug)
	}
	return h.notFound(c)
}

// pageSlug splits /q/<slug> or /p/<slug> into the kind that prefix stands for
// and the slug. Anything else is not served.
func pageSlug(path string) (kind, slug string, ok bool) {
	for prefix, k := range map[string]string{"/q/": KindQuestions, "/p/": KindPublic} {
		if rest, found := strings.CutPrefix(path, prefix); found {
			if !validSlug(rest) {
				return "", "", false
			}
			return k, rest, true
		}
	}
	return "", "", false
}

// plain answers with a short text and the locked-down policy. Every answer on
// the pages host, errors included, carries the base headers.
func (h *hostRouter) plain(c fiber.Ctx, status int, msg string) error {
	setBaseHeaders(c, notFoundCSP)
	c.Set("Cache-Control", "no-store")
	c.Set("Content-Type", "text/plain; charset=utf-8")
	return c.Status(status).SendString(msg)
}

// wrapper answers a page opened directly in a tab: a small fixed page of our
// own with a read-only banner and the real page in a sandboxed frame. This
// avoids injecting a banner into untrusted HTML.
func (h *hostRouter) wrapper(c fiber.Ctx, p *Page) error {
	// Rendered to a buffer first: a render error must become our own 500 with
	// the locked-down headers, not fall through to the hub's error handler.
	var buf bytes.Buffer
	query := frameQuery(p)
	v := WrapperView{Title: p.Title, FramePath: "/q/" + p.Slug + query, Old: oldNote(p, "/q/"+p.Slug)}
	if p.Kind == KindPublic {
		v = WrapperView{Title: p.Title, FramePath: "/p/" + p.Slug + query, Public: true, AbuseContact: h.cfg.AbuseContact}
	}
	if err := Wrapper(v).Render(c.Context(), &buf); err != nil {
		logctx.L(c.Context(), h.log).Error("pages host: render wrapper", zap.Error(err))
		return h.plain(c, fiber.StatusInternalServerError, "something went wrong")
	}
	setBaseHeaders(c, wrapperCSP)
	c.Set("Cache-Control", "no-store")
	c.Set("Vary", "Sec-Fetch-Dest")
	c.Set("Content-Type", "text/html; charset=utf-8")
	return c.Send(buf.Bytes())
}
