package apps

import (
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

// hubConfig is the Fiber config of the hub.
func hubConfig(log *zap.Logger) fiber.Config {
	cfg := fiber.Config{
		AppName:      "iamhero.dev",
		ErrorHandler: errorHandler(log),
		// Task attachments are images up to 5 MB (internal/attachment);
		// the default 4 MB limit would reject them before the handler. A task
		// page is up to 15 MB: the limit fits it and capBodies holds every
		// other route to 6 MB.
		BodyLimit: pagesBodyLimit,
	}
	trustProxy(&cfg)
	return cfg
}

// Client IP behind Cloudflare + Caddy.
//
// The hub listens on loopback; only Caddy reaches it. Caddy resolves the real
// visitor (trusted_proxies = Cloudflare ranges, client_ip_headers
// Cf-Connecting-Ip) and sends it as X-Real-IP (snippet proxy_common). Without
// this config c.IP() returned Caddy's 127.0.0.1 for everyone: wrong IPs on the
// sessions list, and every visitor shared one device-login rate-limit bucket.
//
// The header is honoured only from a loopback peer, so a request that somehow
// reaches the port from elsewhere cannot spoof its IP.
const proxyIPHeader = "X-Real-IP"

// trustProxy sets the proxy fields of cfg.
func trustProxy(cfg *fiber.Config) {
	cfg.TrustProxy = true
	cfg.TrustProxyConfig = fiber.TrustProxyConfig{Loopback: true}
	cfg.ProxyHeader = proxyIPHeader
}
