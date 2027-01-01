package apps

import (
	"io/fs"

	"github.com/gofiber/fiber/v3"

	staticfs "iamhero.dev/static"
)

// registerServiceWorker serves /sw.js (HERO-235, Web Push). A service worker's
// scope is its own directory, so it must live at the root, not under /static.
// It is public (the browser fetches it without a session) and holds no secret.
// no-cache makes the browser re-check it on every update check, so a fixed
// worker reaches devices at once; Service-Worker-Allowed pins the scope to "/".
func registerServiceWorker(app *fiber.App) {
	app.Get("/sw.js", func(c fiber.Ctx) error {
		data, err := fs.ReadFile(staticfs.PublicFS, "public/sw.js")
		if err != nil {
			return c.SendStatus(fiber.StatusNotFound)
		}
		c.Set(fiber.HeaderContentType, "text/javascript; charset=utf-8")
		c.Set(fiber.HeaderCacheControl, "no-cache")
		c.Set("Service-Worker-Allowed", "/")
		return c.Send(data)
	})
}
