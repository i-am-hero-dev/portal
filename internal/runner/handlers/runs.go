package handlers

import (
	"context"
	"errors"
	"strings"
	"time"

	"iamhero.dev/internal/runner/model"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// SetRuns enables the run endpoints (HERO-156 step 3). Without it only
// pairing and hello are served.
func (h *Handler) SetRuns(rs runner.RunService) { h.runs = rs }

// SetLeaseWait changes how long an empty lease call is held open (tests).
func (h *Handler) SetLeaseWait(d time.Duration) { h.leaseWait = d }

// registerRunAPI adds lease and report to the runner-token group.
func (h *Handler) registerRunAPI(api fiber.Router) {
	api.Post("/lease", h.lease)
	api.Post("/runs/:id/report", h.report)
	api.Post("/runs/:id/log", h.postRunLog)
	h.registerDeliveryAPI(api)
	h.registerVerifyAPI(api)
}

// registerRunPages adds the task page fragment and its buttons (session).
func (h *Handler) registerRunPages(r fiber.Router) {
	r.Get("/tasks/:id/runs", h.runsFragment)
	r.Get("/tasks/:id/runs/log", h.runLogFragment)
	r.Post("/tasks/:id/runs/test", h.startTest)
	r.Post("/tasks/:id/runs/auto", h.startAuto)
	r.Post("/tasks/:id/runs/hands-on", h.startHandsOn)
	r.Post("/tasks/:id/runs/:run/resume", h.resumeRun)
	r.Post("/tasks/:id/runs/:run/takeover", h.takeOverRun)
	r.Post("/tasks/:id/runs/:run/stop", h.stopRun)
}

func (h *Handler) lease(c fiber.Ctx) error {
	if h.runs == nil {
		return c.SendStatus(fiber.StatusNoContent)
	}
	noStore(c) // the reply carries MCPToken and EndpointKey (HERO-215)
	r, err := h.runs.Lease(c.Context(), FromContext(c.Context()), h.leaseWait)
	if errors.Is(err, runner.ErrRunNotFound) {
		return c.SendStatus(fiber.StatusNoContent)
	}
	if err != nil {
		return err
	}
	return c.JSON(proto.Run{ID: r.ID.Hex(), TaskKey: r.TaskKey, Mode: r.Mode, Repos: r.Repos, Title: r.Title, MCPToken: r.MCPToken, EndpointBase: r.EndpointBase, EndpointKey: r.EndpointKey, ResumeSession: r.ResumeSession, TakeOver: r.TakeOver, Secrets: h.sealedSecrets(c, r), Template: r.Template, Skills: r.Skills, AgentSecrets: r.TemplateSecrets, AgentHosts: r.TemplateHosts})
}

func (h *Handler) report(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrRunNotFound
	}
	noStore(c)
	var req proto.Report
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	r, err := h.runs.Report(c.Context(), FromContext(c.Context()), c.Params("id"),
		&runner.Report{State: req.State, SessionID: req.SessionID, Folder: req.Folder, ExitCode: req.ExitCode, Error: req.Error, Step: req.Step})
	if err != nil {
		return err
	}
	return c.JSON(proto.ReportReply{Cancel: r.CancelRequested, State: r.State})
}

// runsFragment is #task-runs on the task page.
func (h *Handler) runsFragment(c fiber.Ctx) error {
	return h.renderRuns(c, "")
}

func (h *Handler) renderRuns(c fiber.Ctx, msg string) error {
	if h.runs == nil {
		return c.SendString("") // runs not wired: render nothing
	}
	id, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return errx.NotFound("task not found")
	}
	rs, err := h.runs.ListByTask(c.Context(), id)
	if err != nil {
		return err
	}
	forAgent, prs, err := h.runs.TaskView(c.Context(), id)
	if err != nil {
		return err
	}
	source, err := h.runs.TaskSource(c.Context(), id)
	if err != nil {
		return err
	}
	machines, err := h.svc.List(c.Context())
	if err != nil {
		return err
	}
	data := views.RunsData{
		TaskID: id.Hex(), Runs: rs, ForAgent: forAgent, PRs: prs, Source: source, Now: utc.Now(), Error: msg,
		Machines: views.MachineOptions(machines, utc.Now()),
	}
	if h.defaults != nil {
		def, derr := h.defaults.ForTask(c.Context(), id.Hex())
		if derr != nil {
			return derr
		}
		if def != nil {
			data.DefaultMode = def.Mode
			if def.RunnerID != nil {
				data.DefaultRunner = def.RunnerID.Hex()
			}
		}
	}
	return renderHTML(c, views.RunsFragment(data))
}

func (h *Handler) startTest(c fiber.Ctx) error    { return h.startMode(c, model.ModeTest) }
func (h *Handler) startAuto(c fiber.Ctx) error    { return h.startMode(c, model.ModeAuto) }
func (h *Handler) startHandsOn(c fiber.Ctx) error { return h.startMode(c, model.ModeHandsOn) }

// startMode starts a run in mode on the machine picked in the form
// ("runner": a runner id, empty = any machine). A machine that is not one
// of the owner's paired runners is refused with the reason.
func (h *Handler) startMode(c fiber.Ctx, mode string) error {
	if h.runs == nil {
		return runner.ErrNoWorkflows
	}
	var pin *bson.ObjectID
	if raw := c.FormValue("runner"); raw != "" {
		rn, err := h.ownRunner(c.Context(), raw)
		if err != nil {
			return h.renderRuns(c, err.Error())
		}
		// A run pinned to a machine that cannot do the mode would wait for
		// the lease timeout: refuse now (HERO-214).
		if !rn.CanDo(mode) {
			return h.renderRuns(c, "that machine cannot do "+mode+" runs (it reports: "+strings.Join(rn.Status.Modes, ", ")+")")
		}
		pin = &rn.ID
	}
	return h.startRun(c, func(ctx context.Context, taskID string) (*model.Run, error) {
		return h.runs.StartOn(ctx, taskID, mode, pin)
	})
}

// ownRunner checks that raw is a runner of the tenant that is not revoked.
func (h *Handler) ownRunner(ctx context.Context, raw string) (*model.Runner, error) {
	rs, err := h.svc.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		if r.ID.Hex() == raw && r.RevokedAt == nil {
			return r, nil
		}
	}
	return nil, errx.Validation("that machine is not one of your paired runners")
}

func (h *Handler) resumeRun(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrNoWorkflows
	}
	run := c.Params("run")
	return h.startRun(c, func(ctx context.Context, taskID string) (*model.Run, error) { return h.runs.Resume(ctx, taskID, run) })
}

func (h *Handler) startRun(c fiber.Ctx, start func(ctx context.Context, taskID string) (*model.Run, error)) error {
	if _, err := start(c.Context(), c.Params("id")); err != nil {
		var de *errx.Error
		// A refusal the owner can act on (claimed, not a next action, a run
		// going) is shown in the line; anything else is a real error status.
		if errors.As(err, &de) && (de.Kind() == errx.KindConflict || de.Kind() == errx.KindValidation) {
			return h.renderRuns(c, de.Error())
		}
		return err
	}
	return h.renderRuns(c, "")
}

func (h *Handler) stopRun(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrRunNotFound
	}
	if err := h.runs.Stop(c.Context(), c.Params("id"), c.Params("run")); err != nil {
		var de *errx.Error
		if errors.As(err, &de) && de.Kind() == errx.KindConflict {
			return h.renderRuns(c, de.Error())
		}
		return err
	}
	return h.renderRuns(c, "")
}

// Runs is the run service (for MCP get_task, HERO-160); nil when runs are
// not wired.
func (h *Handler) Runs() runner.RunService { return h.runs }

// takeOverRun opens an auto run's session in herdr by hand (HERO-206).
func (h *Handler) takeOverRun(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrNoWorkflows
	}
	run := c.Params("run")
	return h.startRun(c, func(ctx context.Context, taskID string) (*model.Run, error) { return h.runs.TakeOver(ctx, taskID, run) })
}

// noStore keeps proxies and caches from storing a reply that carries a
// credential (the run's MCP token, the model endpoint key).
func noStore(c fiber.Ctx) { c.Set(fiber.HeaderCacheControl, "no-store") }

// Machines is the runner service (paired machines); MCP start_run checks the
// machine it is given against it, like the task page does (HERO-284).
func (h *Handler) Machines() runner.Service { return h.svc }
