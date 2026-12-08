// Package static embeds compiled frontend assets (CSS, JS, images) so they are
// bundled into the binary. This eliminates external file dependencies at runtime
// and ensures deployment is a single binary.
package static

import "embed"

// FS contains all static assets (css/, js/, images/) embedded at compile time.
// The Fiber server serves these under the /static URL prefix.
//
//go:embed all:css all:js
var FS embed.FS

// PublicFS contains root-level public files (favicon, manifest, etc.)
// served at the site root (e.g. /favicon.ico, /site.webmanifest).
//
//go:embed all:public
var PublicFS embed.FS
