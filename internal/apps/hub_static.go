// Package apps — hub_static.go contains helpers for serving static/public files,
// loading cryptographic keys, and provider availability logging.
package apps

import (
	"crypto/rsa"
	"fmt"
	"io/fs"
	"mime"
	"os"
	"path/filepath"

	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/auth/provider"
	publicviews "iamhero.dev/internal/public/views"
	staticfs "iamhero.dev/static"
)

// registerPublicRoutes registers the landing page, robots.txt, and root-level
// static files (favicon, manifest, etc.) that must be served without authentication.
func registerPublicRoutes(app *fiber.App) {
	app.Get("/", func(c fiber.Ctx) error {
		c.Set("Content-Type", "text/html; charset=utf-8")
		return publicviews.HomePage().Render(c.Context(), c)
	})

	// robots.txt — disallow crawling while in early access.
	app.Get("/robots.txt", func(c fiber.Ctx) error {
		c.Set("Content-Type", "text/plain")
		return c.SendString("User-agent: *\nAllow: /llm.md\nAllow: /llms.txt\nDisallow: /\n")
	})

	registerPublicFiles(app)
	registerServiceWorker(app)
}

// logProviderAvailability logs which auth providers are configured at startup.
func logProviderAvailability(log *zap.Logger, cfg *config.Config, registry *provider.Registry) {
	oauthProviders := registry.AvailableOAuthProviders()
	smtpConfigured := cfg.SMTP.IsConfigured()

	log.Info("auth providers available",
		zap.Strings("oauth", oauthProviders),
		zap.Bool("smtp", smtpConfigured),
	)

	if cfg.App.Env == "production" && !smtpConfigured {
		log.Warn("SMTP not configured — magic link authentication is unavailable")
	}

	if len(oauthProviders) == 0 {
		log.Warn("no OAuth providers configured — only magic link authentication available")
	}

	if cfg.App.Env == "production" && len(oauthProviders) == 0 && !smtpConfigured {
		log.Error("no authentication methods available")
	}
}

// registerPublicFiles serves root-level public files (favicon, manifest, etc.)
// from the embedded public/ directory. These files must be at predictable root paths
// for browser compatibility (e.g. /favicon.ico, /site.webmanifest).
func registerPublicFiles(app *fiber.App) {
	files := []string{
		"favicon.ico",
		"favicon.svg",
		"favicon-96x96.png",
		"apple-touch-icon.png",
		"site.webmanifest",
		"web-app-manifest-192x192.png",
		"web-app-manifest-512x512.png",
	}
	for _, name := range files {
		fileName := name // capture for closure
		app.Get("/"+fileName, func(c fiber.Ctx) error {
			data, err := fs.ReadFile(staticfs.PublicFS, "public/"+fileName)
			if err != nil {
				return c.SendStatus(fiber.StatusNotFound)
			}
			ct := mime.TypeByExtension(filepath.Ext(fileName))
			if ct != "" {
				c.Set("Content-Type", ct)
			}
			return c.Send(data)
		})
	}
}

// loadRSAPrivateKey reads a PEM file and parses the RSA private key.
// Used by Apple Sign-In which still uses file-based keys.
func loadRSAPrivateKey(path string) (*rsa.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read private key file: %w", err)
	}

	key, err := jwt.ParseRSAPrivateKeyFromPEM(data)
	if err != nil {
		return nil, fmt.Errorf("parse RSA private key: %w", err)
	}
	return key, nil
}
