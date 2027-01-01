package handlers

import (
	"context"
	"strings"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/push"
	"iamhero.dev/internal/push/testjob"
	"iamhero.dev/internal/push/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// TestJobs runs the settings test in the waiter and reads what it stored.
type TestJobs interface {
	Start(context.Context, testjob.Input) error
	Status(context.Context, testjob.Input) (testjob.Result, bool, error)
	// Last is the user's newest finished test.
	Last(ctx context.Context, tenantID, userID string) (testjob.Result, bool, error)
	// Pending is the key of the user's test that still runs, "" when none.
	Pending(ctx context.Context, tenantID, userID string) (string, error)
}

// TestResponse is a finished test: Text is what the page shows.
type TestResponse struct {
	Text   string `json:"text"`
	Sent   int    `json:"sent"`
	Gone   int    `json:"gone"`
	Failed bool   `json:"failed"`
}

// fillTest puts the running test, or how the last one went, into the panel.
func (h *Handler) fillTest(c fiber.Ctx, uid string, data *views.PanelData) error {
	tid := tenant.MustGet(c.Context())
	pending, err := h.jobs.Pending(c.Context(), tid, uid)
	if err != nil {
		return err
	}
	data.PendingTest = pending
	last, found, err := h.jobs.Last(c.Context(), tid, uid)
	if err != nil || !found {
		return err
	}
	data.LastTest = testLine(last)
	data.LastFailed = last.Bad()
	return nil
}

// testLine is what the panel shows for a finished test, live and after a reload.
func testLine(r testjob.Result) string {
	return "last test: " + strings.TrimSuffix(r.Line(), ".") + " · " + r.At.UTC().Format("2006-01-02 15:04") + " UTC"
}

func (h *Handler) test(c fiber.Ctx) error {
	uid, err := h.user(c)
	if err != nil {
		return err
	}
	if jerr := requireJSON(c); jerr != nil {
		return jerr
	}
	if h.jobs == nil || !h.svc.Enabled() {
		return errx.Conflict("push test unavailable")
	}
	devices, err := h.svc.Devices(c.Context(), uid)
	if err != nil {
		return err
	}
	if len(devices) == 0 {
		return push.ErrNoDevices
	}
	key := bson.NewObjectID().Hex()
	in := testjob.Input{TenantID: tenant.MustGet(c.Context()), UserID: uid, Key: key}
	if err := h.jobs.Start(c.Context(), in); err != nil {
		return err
	}
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"key": key})
}

func (h *Handler) testStatus(c fiber.Ctx) error {
	uid, err := h.user(c)
	if err != nil {
		return err
	}
	key := c.Params("key")
	if _, keyErr := bson.ObjectIDFromHex(key); keyErr != nil {
		return errx.NotFound("push test not found")
	}
	if h.jobs == nil {
		return errx.Conflict("push test unavailable")
	}
	result, done, err := h.jobs.Status(c.Context(), testjob.Input{TenantID: tenant.MustGet(c.Context()), UserID: uid, Key: key})
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	if !done {
		return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"key": key})
	}
	return c.JSON(TestResponse{
		Text: testLine(result), Sent: result.Sent, Gone: result.Gone, Failed: result.Bad(),
	})
}
