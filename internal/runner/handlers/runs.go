package handlers

import (
	"context"
	"errors"
	"time"

	"iamhero.dev/internal/runner/model"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/views"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// SetRuns enables the run endpoints. Without it only
// pairing and hello are served.
func (h *Handler) SetRuns(rs runner.RunService) { h.runs = rs }

// SetLeaseWait changes how long an empty lease call is held open (tests).
func (h *Handler) SetLeaseWait(d time.Duration) { h.leaseWait = d }

// registerRunAPI adds lease and report to the runner-token group.
func (h *Handler) registerRunAPI(api fiber.Router) {
	api.Post("/lease", h.lease)
	api.Post("/keepers/ended", h.endedRuns)
	api.Post("/runs/:id/report", h.report)
	api.Post("/runs/:id/log", h.postRunLog)
	api.Post("/runs/:id/events", h.postSessionEvents)
	api.Post("/runs/:id/approval", h.sessionApproval)
	api.Post("/runs/:id/commands", h.exchangeCommands)
	api.Post("/runs/:id/relaunch", h.relaunch)
	h.registerDeliveryAPI(api)
	h.registerRepairAPI(api)
	h.registerVerifyAPI(api)
	h.registerTestAPI(api)
	h.registerRulesAPI(api)
	h.registerResolutionAPI(api)
}

// registerRunPages adds the task page fragment and its buttons (session).
func (h *Handler) registerRunPages(r fiber.Router) {
	r.Get("/runner-sessions/:id", h.sessionPage)
	r.Post("/runner-sessions/:id/approvals", h.answerApproval)
	r.Post("/runner-sessions/:id/messages", h.sendMessage)
	r.Post("/runner-sessions/:id/retry", h.retrySession)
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
	noStore(c) // the reply carries MCPToken and EndpointKey
	var req proto.LeaseRequest
	if len(c.Body()) > 0 {
		if err := c.Bind().JSON(&req); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
		}
	}
	r, err := h.runs.Lease(c.Context(), FromContext(c.Context()), h.leaseWait, req.CodexOnly)
	if errors.Is(err, runner.ErrRunNotFound) {
		return c.SendStatus(fiber.StatusNoContent)
	}
	if err != nil {
		return err
	}
	return c.JSON(h.leased(c, r))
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
		&runner.Report{Number: req.Number, KeeperIssue: req.KeeperIssue, KeeperSession: req.KeeperSession, State: req.State, SessionID: req.SessionID, VerdictCode: req.VerdictCode, Folder: req.Folder, ExitCode: req.ExitCode, Error: req.Error, Step: req.Step, Steps: req.Steps, LimitUntil: req.LimitUntil, ReviewFiles: req.ReviewFiles, Past: req.Past})
	if err != nil {
		return err
	}
	return c.JSON(proto.ReportReply{CheckLiveGoal: req.State == model.RunRunning && r.Pipeline == model.CodexPipeline, Cancel: r.CancelRequested, State: r.State, Last: r.LastReport})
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
	facts, err := h.runs.TaskFacts(c.Context(), id)
	if err != nil {
		return err
	}
	machines, err := h.svc.List(c.Context())
	if err != nil {
		return err
	}
	data := views.RunsData{
		TaskID: id.Hex(), Runs: rs, ForAgent: facts.ForAgent, PRs: facts.PRs, Source: facts.Source, Check: facts.Check, Now: utc.Now(), Error: msg, PickedDanger: c.FormValue("danger"), Pipeline: facts.Pipeline,
		Machines: views.MachineOptions(machines, utc.Now()),
	}
	data.Refuse(seatPerson(c), machines)
	if len(rs) > 0 {
		data.MissingPipeline = views.PipelineMissing(rs[0], machines)
	}
	if h.defaults != nil {
		def, derr := h.defaults.ForProject(c.Context(), facts.ProjectID)
		if derr != nil {
			return derr
		}
		if def != nil {
			data.DefaultMode, data.DefaultDanger = def.Mode, def.Danger
			if data.Pipeline == "" {
				data.Pipeline = def.Pipeline
			}
			if def.RunnerID != nil {
				data.DefaultRunner = def.RunnerID.Hex()
			}
		}
	}
	return renderHTML(c, views.RunsFragment(data))
}

func (h *Handler) resumeRun(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrNoWorkflows
	}
	run, ownPage := c.Params("run"), h.ownPageOnly(c) == nil
	return h.startRun(c, func(ctx context.Context, taskID string) (*model.Run, error) {
		return h.runs.Resume(ctx, taskID, run, ownPage)
	})
}

func (h *Handler) startRun(c fiber.Ctx, start func(ctx context.Context, taskID string) (*model.Run, error)) error {
	return h.startRunOn(c, h.renderRuns, start)
}

// startRunOn is startRun for a page that draws its own answer.
func (h *Handler) startRunOn(c fiber.Ctx, draw func(fiber.Ctx, string) error, start func(ctx context.Context, taskID string) (*model.Run, error)) error {
	if err := denyScopedRuns(c.Context()); err != nil {
		return err
	}
	if _, err := start(c.Context(), c.Params("id")); err != nil {
		var de *errx.Error
		// A refusal the owner can act on (claimed, not a next action, a run
		// going) is shown in the line; anything else is a real error status.
		if errors.As(err, &de) && (de.Kind() == errx.KindConflict || de.Kind() == errx.KindValidation) {
			return draw(c, de.Error())
		}
		return err
	}
	return draw(c, "")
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

// Runs is the run service (for MCP get_task); nil when runs are
// not wired.
func (h *Handler) Runs() runner.RunService { return h.runs }

// takeOverRun opens an auto run's session in herdr by hand.
func (h *Handler) takeOverRun(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrNoWorkflows
	}
	if err := h.ownPageOnly(c); err != nil {
		return err
	}
	draw := h.renderRuns
	if c.Get("HX-Target") == "session-takeover" {
		draw = h.renderTakeOver
	}
	run := c.Params("run")
	profileRunner, profile, err := takeOverLogin(c)
	if err != nil {
		return draw(c, err.Error())
	}
	return h.startRunOn(c, draw, func(ctx context.Context, taskID string) (*model.Run, error) {
		return h.runs.TakeOver(ctx, taskID, run, profile, profileRunner)
	})
}

// noStore keeps proxies and caches from storing a reply that carries a
// credential (the run's MCP token, the model endpoint key).
func noStore(c fiber.Ctx) { c.Set(fiber.HeaderCacheControl, "no-store") }

// Machines is the runner service (paired machines); MCP start_run checks the
// machine it is given against it, like the task page does.
func (h *Handler) Machines() runner.Service { return h.svc }

// denyScopedRuns keeps an area-limited session from starting, resuming or
// taking over runs: they run on machines paired for the whole tenant. The MCP
// start_run refuses limited callers the same way.
func denyScopedRuns(ctx context.Context) error {
	if areascope.From(ctx) != nil {
		return errx.Forbidden("only a sign-in without an area limit can start or take over runs")
	}
	return nil
}
