// Package guide serves the files-proxy install guide and downloads
// (HERO-125): /help/files-proxy renders the embedded guide, and
// /downloads/files-proxy/<name> sends the release binaries the deploy puts
// next to the hub (dir "files-proxy" in the release, see scripts/deploy-build.sh).
package guide

import (
	_ "embed"
	"html"
	"os"
	"path/filepath"
	"regexp"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/pkg/markdown"
)

//go:embed files-proxy.md
var guideMD string

// downloadName: only the release files, nothing else from the directory.
var downloadName = regexp.MustCompile(`^(files-proxy-(linux-amd64|linux-arm64|darwin-arm64)|SHA256SUMS)$`)

// Handler serves the guide page and the downloads from dir.
type Handler struct {
	dir  string
	page string // rendered guide HTML (sanitized markdown)
}

// New renders the guide once; dir holds the release files.
func New(dir string) *Handler {
	body, err := markdown.RenderToHTML(guideMD)
	page := string(body)
	if err != nil {
		page = "<pre>" + html.EscapeString(guideMD) + "</pre>"
	}
	return &Handler{dir: dir, page: page}
}

// RegisterPublicRoutes mounts the downloads (no sign-in: a fresh machine
// fetches them with curl).
func (h *Handler) RegisterPublicRoutes(app fiber.Router) {
	app.Get("/downloads/files-proxy/:name", h.download)
}

// RegisterRoutes mounts the guide page (signed in, inside the app layout).
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/help/files-proxy", func(c fiber.Ctx) error {
		c.Set("Content-Type", "text/html; charset=utf-8")
		return Page(h.page).Render(c.Context(), c)
	})
}

func (h *Handler) download(c fiber.Ctx) error {
	name := c.Params("name")
	if !downloadName.MatchString(name) {
		return fiber.ErrNotFound
	}
	p := filepath.Join(h.dir, name)
	if _, err := os.Stat(p); err != nil {
		return fiber.ErrNotFound
	}
	c.Set("X-Content-Type-Options", "nosniff")
	if name == "SHA256SUMS" {
		c.Set("Content-Type", "text/plain; charset=utf-8")
	} else {
		c.Set("Content-Type", "application/octet-stream")
		c.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	}
	return c.SendFile(p)
}
