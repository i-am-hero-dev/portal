# Fiberzap

[Zap](https://github.com/uber-go/zap) logging support for Fiber.

### Install

This middleware supports Fiber v2.

### Signature

```go
fiberzap.New(config ...Config) fiber.Handler
```

### Config

| Property       | Type                            | Description                                                                                                                                                                                             | Default                         |
| :------------- | :------------------------------ | :------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | :------------------------------ |
| Next           | `func(*Ctx) bool`               | Define a function to skip this middleware when returned true                                                                                                                                                                   | `nil`                           |
| Logger | `*zap.Logger`        | Add custom zap logger.                                                                                                                                  | `zap.NewDevelopment()`                      |
| Fields   | `[]string` | Add fields what you want see.                                                                                                                                 | `[]string{"latency", "status", "method", "url"}` |
| Messages       | `[]string`              | Custom response messages. | `[]string{"Server error", "Client error", "Success"}`                           |                
| SkipURIs       | `[]string`              | Skip logging these URI. | `[]string{}`                           |                

### Example

```go
package main

import (
	"logger"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/contrib/fiberzap"
	"go.uber.org/zap"
)

func main() {
	app := fiber.New()
	logger, _ := zap.NewProduction()

	app.Use(fiberzap.New(fiberzap.Config{
		Logger: logger,
	}))

	app.Get("/", func(c *fiber.Ctx) error {
		return c.SendString("Hello, World!")
	})

	logger.Fatal(app.Listen(":3000"))
}
```
