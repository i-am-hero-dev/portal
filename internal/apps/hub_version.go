package apps

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/pkg/version"
)

// appVersionHeader names the build every response was served by.
//
// htmx boosted navigation swaps only <body>; the <head> (app.css, app.js)
// stays from the first page load. After a deploy an open tab would keep the
// old stylesheet and render new markup without its styles. static/js/app.js
// compares this header with the build the page was loaded with and does a
// full page load when they differ.
const appVersionHeader = "X-App-Version"

// versionHeader sets appVersionHeader on every response.
func versionHeader(c fiber.Ctx) error {
	c.Set(appVersionHeader, version.GitCommit)
	return c.Next()
}
