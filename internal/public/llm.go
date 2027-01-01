// Package public serves the unauthenticated text pages meant for machines:
// /llm.md (how an AI agent connects to and uses iamhero) and /llms.txt
// (a pointer to it, the convention many crawlers and agents look for).
//
// The page is built from two parts that must never drift apart: connect.md
// (what only this package knows: URL and sign-in) and the MCP guide (embedded
// in internal/mcpserver, the same text the `guide` tool returns). The guide is
// passed in, so this package does not import mcpserver.
package public

import (
	_ "embed"
	"strings"

	"github.com/gofiber/fiber/v3"
)

//go:embed connect.md
var connectText string

// Document returns the /llm.md text: the connect section with {{BASE}}
// replaced by the app's public URL, followed by the MCP guide verbatim.
func Document(baseURL, guide string) string {
	base := strings.TrimRight(baseURL, "/")
	return strings.ReplaceAll(connectText, "{{BASE}}", base) + guide
}

// llmsTxt is the short pointer served at /llms.txt.
func llmsTxt(baseURL string) string {
	base := strings.TrimRight(baseURL, "/")
	return "# iamhero\n\n> Task tracker for people and AI agents (MCP). Connection, workflow and every tool with a call example:\n\n- [iamhero for AI agents](" + base + "/llm.md)\n"
}

// RegisterRoutes mounts GET /llm.md and GET /llms.txt. Both are public: the
// content is documentation and contains no account data. The text is built
// once at startup because neither input changes while the process runs.
func RegisterRoutes(app *fiber.App, baseURL, guide string) {
	doc := Document(baseURL, guide)
	pointer := llmsTxt(baseURL)
	app.Get("/llm.md", func(c fiber.Ctx) error {
		c.Set("Content-Type", "text/markdown; charset=utf-8")
		c.Set("Cache-Control", "public, max-age=3600")
		return c.SendString(doc)
	})
	app.Get("/llms.txt", func(c fiber.Ctx) error {
		c.Set("Content-Type", "text/plain; charset=utf-8")
		c.Set("Cache-Control", "public, max-age=3600")
		return c.SendString(pointer)
	})
}
