package page

import (
	"bytes"
	"mime"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
)

// notFound answers an address that leads to no page: a readable page for a
// browser, the short text for every other client. The answer does not depend on
// why there is no page.
func (h *hostRouter) notFound(c fiber.Ctx) error {
	c.Set(fiber.HeaderVary, fiber.HeaderAccept)
	if !namesHTML(c.Get(fiber.HeaderAccept)) {
		return h.plain(c, fiber.StatusNotFound, "not found")
	}
	var buf bytes.Buffer
	if err := NotFoundPage().Render(c.Context(), &buf); err != nil {
		logctx.L(c.Context(), h.log).Error("pages host: render not found page", zap.Error(err))
		return h.plain(c, fiber.StatusNotFound, "not found")
	}
	setBaseHeaders(c, notFoundPageCSP)
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set(fiber.HeaderContentType, "text/html; charset=utf-8")
	return c.Status(fiber.StatusNotFound).Send(buf.Bytes())
}

// namesHTML says whether an Accept header names text/html itself and does not
// refuse it with a zero weight. "*/*" does not count: programs send it.
func namesHTML(accept string) bool {
	for _, part := range strings.Split(accept, ",") {
		kind, params, err := mime.ParseMediaType(part)
		if err != nil || kind != "text/html" {
			continue
		}
		weight, given := params["q"]
		if !given {
			return true
		}
		if q, err := strconv.ParseFloat(weight, 64); err == nil && q > 0 {
			return true
		}
	}
	return false
}
