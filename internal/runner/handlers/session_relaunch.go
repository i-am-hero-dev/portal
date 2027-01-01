package handlers

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// leased is a run as its runner sees it, credentials included.
func (h *Handler) leased(c fiber.Ctx, r *model.Run) *proto.Run {
	var goal *proto.SessionGoal
	if r.Goal != nil {
		goal = &proto.SessionGoal{Version: r.Goal.Version, Text: r.Goal.Text}
	}
	var secrets map[string]string
	if r.Review == nil && !r.ReviewsEpic() && r.Orchestrator == nil { // these run nothing of the project
		secrets = h.sealedSecrets(c, r)
	}
	commit, brief, decision, reading, reviewer, report := "", "", "", "", "", ""
	var earlier *model.EarlierBack
	var agreed []model.AgreedDecision
	round := r.ReviewRound
	if r.CommitReview != nil {
		commit, brief, earlier, agreed = r.CommitReview.SHA, r.CommitReview.Brief, r.CommitReview.Earlier, r.CommitReview.Agreed
		round = r.CommitReview.Round
		reviewer = r.CommitReview.Model
		if !r.CommitReview.Report.IsZero() {
			report = r.CommitReview.Report.Hex()
		}
		if !r.CommitReview.Decision.IsZero() {
			decision = r.CommitReview.Decision.Hex()
		}
		if !r.CommitReview.Reading.IsZero() {
			reading = r.CommitReview.Reading.Hex()
		}
	}
	rules, stay := "", false
	if r.Orchestrator != nil {
		rules, stay = r.Orchestrator.Rules, r.Orchestrator.Tick != nil
	}
	return &proto.Run{
		Goal:       goal,
		LeaseEpoch: r.LeaseEpoch, ID: r.ID.Hex(), TaskKey: r.TaskKey, Mode: r.Mode, Pipeline: model.PipelineOf(r), Repos: r.Repos, Title: r.Title, TaskData: r.TaskData, MCPToken: r.MCPToken, EndpointBase: r.EndpointBase, EndpointKey: r.EndpointKey, ResumeSession: r.ResumeSession, TakeOver: r.TakeOver, HostedCopy: r.OpensHandOff() && len(r.Repos) > 0, Profile: r.Profile, Secrets: secrets, Template: r.Template, Skills: r.Skills, AgentSecrets: r.TemplateSecrets, AgentHosts: r.TemplateHosts,
		TierNote: r.TierNote, TierTests: r.TierTests, ReadFirst: r.ReadFirst, Danger: r.Danger, Orchestrator: r.Orchestrator != nil, Rules: rules, Stay: stay, Start: proto.StartOf(r), Review: r.Review, QA: r.QA, ReviewTasks: r.ReviewTasks, ReviewCommit: commit, ReviewBrief: brief, ReviewMeasure: r.CommitReview != nil && r.CommitReview.Measure, ReviewBriefNote: r.CommitReview != nil && r.CommitReview.BriefNote, ReviewModel: reviewer, ReviewEarlier: earlier, ReviewRound: round, ReviewAgreed: agreed, Decision: decision, Reading: reading, ReviewReport: report,
		Repair: r.Repair, Merged: h.mergedBranches(c.Context(), r),
	}
}

// relaunch gives the paired runner fresh credentials for a session a person
// asked to continue.
func (h *Handler) relaunch(c fiber.Ctx) error {
	noStore(c)
	if h.runs == nil {
		return runner.ErrRunNotFound
	}
	r, err := h.runs.Relaunch(c.Context(), FromContext(c.Context()), c.Params("id"))
	if err != nil {
		return err
	}
	return c.JSON(h.leased(c, r))
}
