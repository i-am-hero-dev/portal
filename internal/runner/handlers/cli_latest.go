package handlers

import (
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner/release"
	"iamhero.dev/pkg/errx"
)

// PathCLILatest is where the plugin's wrapper script asks for the newest
// iamhero CLI binary of its platform.
const PathCLILatest = "/api/v1/cli/latest"

// CLILatestResponse names the newest CLI binary: its version (short commit),
// the hex sha256 the download must match, and a short-lived download link
// (5 minutes). TeamID is the Apple Developer Team ID that signs the macOS
// binary, so the installer can verify the signature; omitted for linux.
type CLILatestResponse struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	URL     string `json:"url"`
	TeamID  string `json:"team_id,omitempty"`
}

// SetCLITeamID sets the Apple Team ID reported for darwin downloads (config,
// never in code). Empty = the field is left out.
func (h *Handler) SetCLITeamID(id string) { h.cliTeamID = id }

// registerCLILatest registers the CLI download offer. It is public on
// purpose: a fresh machine downloads the binary before `iamhero login` can
// give it a token. The binary is the runner release, so the hub reads the
// same manifest runners self-update from; the link is short-lived and the
// route is rate limited per IP (package publiclimit).
func (h *Handler) registerCLILatest(r fiber.Router) {
	r.Get(PathCLILatest, h.cliLatest)
}

func (h *Handler) cliLatest(c fiber.Ctx) error {
	platform := c.Query("platform")
	if !release.ValidPlatform(platform) {
		return errx.Validation("platform must be darwin/arm64, darwin/amd64, linux/arm64 or linux/amd64")
	}
	u := h.updates.Latest(c.Context(), platform)
	if u == nil {
		return errx.NotFound("no iamhero CLI release is published for " + platform)
	}
	out := CLILatestResponse{Version: u.Version, SHA256: u.SHA256, URL: u.URL}
	if strings.HasPrefix(platform, "darwin/") {
		out.TeamID = h.cliTeamID
	}
	return c.JSON(out)
}
