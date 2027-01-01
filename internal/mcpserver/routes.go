// Package mcpserver — routes.go mounts the endpoint and carries the caller into it.
package mcpserver

import (
	"context"
	"net/http"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/fiberzap"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/redisstat"
	"iamhero.dev/pkg/tenant"
)

// RegisterRoutes mounts POST /mcp on the protected group. The fiber request
// context (tenant, actor, token) is copied onto the net/http request because
// the adaptor builds a fresh one.
func (s *Server) RegisterRoutes(r fiber.Router) {
	r.Post("/mcp", func(c fiber.Ctx) error {
		method := rpcMethod(c.Body())
		fiberzap.SetRPCMethod(c, method)
		ctx := c.Context()
		h := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			s.handler.ServeHTTP(w, req.WithContext(withParentOf(carryAuth(req.Context(), ctx), s.parentOf)))
		})
		if err := adaptor.HTTPHandler(h)(c); err != nil {
			return err
		}
		s.news.after(c, method)
		return nil
	})
}

// carryAuth copies the values the services need from the fiber context.
// Every value the storages or services read from ctx must be listed here: the
// MCP handler runs on a fresh net/http context. Without the area scope an
// area-restricted token would silently reach every area (TestCarryAuth).
func carryAuth(dst, src context.Context) context.Context {
	dst = redisstat.Carry(mg.CarryOpStats(dst, src), src)
	dst = tenant.Set(logctx.Carry(dst, src), tenant.Get(src))
	dst = actor.Set(dst, actor.FromContext(src, tenant.Get(src)))
	// Whose key this is: without it a shared tenant's member would be taken
	// for the tenant and miss (or reach) somebody's vaults and sessions.
	dst = actor.WithOwner(dst, actor.Owner(src))
	if sc := areascope.From(src); sc != nil {
		dst = areascope.With(dst, sc)
	}
	return tokenhandlers.WithToken(dst, tokenhandlers.TokenFromContext(src))
}
