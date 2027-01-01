package entitlements

import (
	"encoding/json"
	"fmt"
	"html"
	"math"
	"net/url"
	pathpkg "path"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
)

// refuse writes the 429 answer.
func refuse(c fiber.Ctx, s surface, limit int, wait time.Duration) error {
	secs := int(math.Ceil(wait.Seconds()))
	if secs < 1 {
		secs = 1
	}
	msg := fmt.Sprintf("rate limit reached: your plan or rate level allows %d %s requests a minute, try again in %d seconds", limit, s, secs)
	c.Set(fiber.HeaderRetryAfter, strconv.Itoa(secs))
	// X-Error is the header htmx forms show next to the form (app.js).
	c.Set("X-Error", url.QueryEscape(msg))
	if s == surfaceMCP {
		return c.Status(fiber.StatusTooManyRequests).JSON(rpcError{
			JSONRPC: "2.0", ID: requestID(c.Body()),
			Error: rpcErrorBody{Code: -32000, Message: msg},
		})
	}
	if c.Get("HX-Request") == "true" {
		c.Set("Content-Type", "text/html; charset=utf-8")
		return c.Status(fiber.StatusTooManyRequests).SendString(`<p class="t-form-error" role="alert">` + html.EscapeString(msg) + `</p>`)
	}
	return c.Status(fiber.StatusTooManyRequests).JSON(apiError{Error: apiErrorBody{Code: "RATE_LIMITED", Message: msg}})
}

// rpcError is a JSON-RPC 2.0 error response.
type rpcError struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   rpcErrorBody    `json:"error"`
}

type rpcErrorBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// apiError mirrors the hub's JSON error shape {"error":{code,message}}.
type apiError struct {
	Error apiErrorBody `json:"error"`
}

type apiErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// requestID reads the JSON-RPC id of the refused call so the client can
// match the error to its request; a batch or unreadable body answers null.
func requestID(body []byte) json.RawMessage {
	var req struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(body, &req); err != nil || len(req.ID) == 0 {
		return json.RawMessage("null")
	}
	return req.ID
}

// normPath lowercases and cleans a request path the way the router matches
// it, keeping one trailing slash ("/mcp/", exempt prefixes).
func normPath(raw string) string {
	p := pathpkg.Clean("/" + strings.ToLower(raw))
	if strings.HasSuffix(raw, "/") && p != "/" {
		p += "/"
	}
	return p
}
