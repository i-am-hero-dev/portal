package view

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/views"
)

// CalibrationHandler serves GET /settings/calibration (HERO-143).
type CalibrationHandler struct{ reader task.CalibrationReader }

// NewCalibrationHandler creates the handler; the task service is the reader.
func NewCalibrationHandler(r task.CalibrationReader) *CalibrationHandler {
	return &CalibrationHandler{reader: r}
}

// RegisterRoutes registers the page on a protected group.
func (h *CalibrationHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/settings/calibration", h.page)
}

func (h *CalibrationHandler) page(c fiber.Ctx) error {
	cal, err := h.reader.Calibration(c.Context())
	if err != nil {
		return err
	}
	return renderTempl(c, views.CalibrationPage(views.CalibrationData{Cal: cal}))
}
