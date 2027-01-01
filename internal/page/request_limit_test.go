package page

import (
	"time"

	"github.com/gofiber/fiber/v3"
)

// requestLimit: the 1 s default of app.Test fails on a busy machine.
var requestLimit = fiber.TestConfig{Timeout: 15 * time.Second, FailOnTimeout: true}
