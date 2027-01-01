// Package oauth — handler.go exposes the endpoints MCP clients discover:
// RFC 9728 protected-resource metadata, RFC 8414 server metadata, RFC 7591
// registration, /oauth/authorize (consent page) and /oauth/token.
package oauth

import (
	"errors"
	"net/url"
	"strings"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Handler serves the OAuth endpoints.
type Handler struct {
	svc   *Service
	base  string // public base URL, e.g. https://iamhero.dev
	areas AreaLister
}

// NewHandler creates the handler.
func NewHandler(svc *Service, baseURL string, areas AreaLister) *Handler {
	return &Handler{svc: svc, base: baseURL, areas: areas}
}

// RegisterRoutes mounts the public endpoints (they must work without a
// session; /oauth/authorize checks the session itself).
func (h *Handler) RegisterRoutes(app fiber.Router) {
	app.Get("/.well-known/oauth-protected-resource", h.resourceMetadata)
	app.Get("/.well-known/oauth-protected-resource/mcp", h.resourceMetadata)
	app.Get("/.well-known/oauth-authorization-server", h.serverMetadata)
	app.Post("/oauth/register", h.register)
	app.Get("/oauth/authorize", h.authorizePage)
	app.Post("/oauth/authorize", h.authorize)
	app.Post("/oauth/token", h.token)
}

// Challenge answers unauthenticated /mcp calls with 401 and the header
// that tells MCP clients where to start OAuth.
func (h *Handler) Challenge() fiber.Handler {
	return func(c fiber.Ctx) error {
		if tenant.Get(c.Context()) != "" {
			return c.Next()
		}
		c.Set(fiber.HeaderWWWAuthenticate, `Bearer resource_metadata="`+h.base+`/.well-known/oauth-protected-resource"`)
		return c.Status(fiber.StatusUnauthorized).JSON(oauthError{Error: "invalid_token", Description: "sign in with OAuth or send an API token"})
	}
}

type resourceMeta struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	BearerMethods        []string `json:"bearer_methods_supported"`
}

func (h *Handler) resourceMetadata(c fiber.Ctx) error {
	return c.JSON(resourceMeta{Resource: h.base + "/mcp", AuthorizationServers: []string{h.base}, BearerMethods: []string{"header"}})
}

type serverMeta struct {
	Issuer                 string   `json:"issuer"`
	AuthorizationEndpoint  string   `json:"authorization_endpoint"`
	TokenEndpoint          string   `json:"token_endpoint"`
	RegistrationEndpoint   string   `json:"registration_endpoint"`
	ResponseTypes          []string `json:"response_types_supported"`
	GrantTypes             []string `json:"grant_types_supported"`
	CodeChallengeMethods   []string `json:"code_challenge_methods_supported"`
	TokenEndpointAuthMeths []string `json:"token_endpoint_auth_methods_supported"`
	Scopes                 []string `json:"scopes_supported"`
}

func (h *Handler) serverMetadata(c fiber.Ctx) error {
	return c.JSON(serverMeta{
		Issuer: h.base, AuthorizationEndpoint: h.base + "/oauth/authorize",
		TokenEndpoint: h.base + "/oauth/token", RegistrationEndpoint: h.base + "/oauth/register",
		ResponseTypes: []string{"code"}, GrantTypes: []string{"authorization_code", "refresh_token"},
		CodeChallengeMethods: []string{"S256"}, TokenEndpointAuthMeths: []string{"none"},
		Scopes: []string{"tasks:write"},
	})
}

type oauthError struct {
	Error       string `json:"error"`
	Description string `json:"error_description,omitempty"`
}

type registerIn struct {
	ClientName   string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
}

type registerOut struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	ClientIDIssuedAt        int64    `json:"client_id_issued_at"`
}

func (h *Handler) register(c fiber.Ctx) error {
	var in registerIn
	if err := c.Bind().JSON(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oauthError{Error: "invalid_client_metadata", Description: "body must be JSON"})
	}
	cl, err := h.svc.Register(c.Context(), in.ClientName, in.RedirectURIs)
	if errors.Is(err, ErrTooManyClients) {
		return c.Status(fiber.StatusTooManyRequests).JSON(oauthError{Error: "temporarily_unavailable", Description: err.Error()})
	}
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oauthError{Error: "invalid_redirect_uri", Description: err.Error()})
	}
	return c.Status(fiber.StatusCreated).JSON(registerOut{
		ClientID: cl.ClientID, ClientName: cl.Name, RedirectURIs: cl.RedirectURIs,
		GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"},
		TokenEndpointAuthMethod: "none", ClientIDIssuedAt: cl.CreatedAt.Unix(),
	})
}

// authRequest is what /oauth/authorize receives (query on GET, form on POST).
type authRequest struct {
	ClientID, RedirectURI, Challenge, Method, State, ResponseType string
}

func readAuthRequest(get func(string) string) authRequest {
	return authRequest{
		ClientID: get("client_id"), RedirectURI: get("redirect_uri"),
		Challenge: get("code_challenge"), Method: get("code_challenge_method"),
		State: get("state"), ResponseType: get("response_type"),
	}
}

func (h *Handler) authorizePage(c fiber.Ctx) error {
	req := readAuthRequest(func(k string) string { return c.Query(k) })
	// Bad client or redirect: show the error here, never redirect to an
	// unverified URI (open redirect).
	cl, err := h.svc.Client(c.Context(), req.ClientID, req.RedirectURI)
	if err != nil {
		return h.page(c, fiber.StatusBadRequest, ConsentPage(ConsentData{Error: "Unknown client or redirect address. Start the connection again from your MCP client."}))
	}
	if req.ResponseType != "code" || req.Method != "S256" || req.Challenge == "" {
		// Shown here, not redirected: an unauthenticated visitor could register
		// a client with any https redirect and use this 302 as an open
		// redirector (HERO-341). The client learns of the error from the
		// page, which only a broken client request can reach.
		return h.page(c, fiber.StatusBadRequest, ConsentPage(ConsentData{Error: "Invalid authorization request: response_type=code with PKCE S256 is required. Start the connection again from your MCP client."}))
	}
	if authmw.GetUserIDFromSession(c) == "" || tenant.Get(c.Context()) == "" {
		authmw.SetAfterLogin(c, c.OriginalURL())
		return c.Redirect().To("/login")
	}
	areas, err := h.areas.Areas(c.Context())
	if err != nil {
		return err
	}
	return h.page(c, fiber.StatusOK, ConsentPage(ConsentData{Client: cl.Name, Redirect: originOf(req.RedirectURI), Local: isLoopback(req.RedirectURI), Req: req, Areas: areas}))
}

// authorize handles the consent form. The session cookie is SameSite=Lax,
// so another site cannot submit this form as the user (no CSRF token needed).
func (h *Handler) authorize(c fiber.Ctx) error {
	req := readAuthRequest(func(k string) string { return c.FormValue(k) })
	cl, err := h.svc.Client(c.Context(), req.ClientID, req.RedirectURI)
	if err != nil {
		return h.page(c, fiber.StatusBadRequest, ConsentPage(ConsentData{Error: "Unknown client or redirect address."}))
	}
	if tenant.Get(c.Context()) == "" || authmw.GetUserIDFromSession(c) == "" {
		return errx.Unauthorized("sign in first")
	}
	// A grant hands out a token for the whole account (or the chosen areas):
	// not from a demo or area-limited session, and only from the consent page
	// itself, not from another site (HERO-360).
	if demomode.Active(c.Context()) || areascope.From(c.Context()) != nil {
		return errx.Forbidden("this sign-in cannot grant access to other apps")
	}
	if site := c.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return errx.Forbidden("the consent form must be sent from this site")
	}
	if c.FormValue("decision") != "allow" {
		return redirectError(c, req, "access_denied", "the user denied access")
	}
	limit, err := h.chosenAreas(c)
	if err != nil {
		return redirectError(c, req, "invalid_request", err.Error())
	}
	code, err := h.svc.IssueCode(c.Context(), cl, req.RedirectURI, req.Challenge, limit)
	if err != nil {
		return redirectError(c, req, "invalid_request", err.Error())
	}
	q := url.Values{"code": {code}}
	if req.State != "" {
		q.Set("state", req.State)
	}
	return c.Redirect().To(withQuery(req.RedirectURI, q))
}

func (h *Handler) page(c fiber.Ctx, status int, comp templ.Component) error {
	c.Set("X-Frame-Options", "DENY") // no clickjacking of the consent button
	c.Set("Content-Type", "text/html; charset=utf-8")
	c.Status(status)
	return comp.Render(c.Context(), c)
}

// redirectError sends an OAuth error back to the (already verified) client.
func redirectError(c fiber.Ctx, req authRequest, code, desc string) error {
	q := url.Values{"error": {code}, "error_description": {desc}}
	if req.State != "" {
		q.Set("state", req.State)
	}
	return c.Redirect().To(withQuery(req.RedirectURI, q))
}

func withQuery(raw string, q url.Values) string {
	sep := "?"
	if strings.Contains(raw, "?") {
		sep = "&"
	}
	return raw + sep + q.Encode()
}

func originOf(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Scheme + "://" + u.Host
	}
	return raw
}

func isLoopback(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := u.Hostname()
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}
