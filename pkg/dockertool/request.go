package dockertool

import (
	"time"

	"github.com/gofiber/fiber/v3"
)

// RequestLimit is for every app.Test(req, dockertool.RequestLimit).
// Fiber's own limit is 1 s for the whole request, too little on a busy CI
// runner or while another session runs its tests on the same machine.
var RequestLimit = fiber.TestConfig{Timeout: 15 * time.Second, FailOnTimeout: true}
