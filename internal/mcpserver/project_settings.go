package mcpserver

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/logctx"
)

// ProjectSettings reads a project's run defaults; nil when none are saved.
type ProjectSettings interface {
	ForProject(ctx context.Context, projectID bson.ObjectID) (*runnermodel.RunDefault, error)
}

// ProjectSettingsOut are the settings that hold for everybody who works on the
// project. What one member allows on their own machines is not among them.
type ProjectSettingsOut struct {
	// ReviewEveryHandOver: another model reviews every hand-over, and merging and
	// closing wait for its ok.
	ReviewEveryHandOver bool `json:"review_every_hand_over"`
	// AutoMerge: a pull request of an agent run is merged once its checks passed.
	AutoMerge bool `json:"auto_merge"`
	// RequiredChecks must be on the pull request and pass; none = every check that ran.
	RequiredChecks []string `json:"required_checks,omitempty"`
	DefaultRepo    string   `json:"default_repo,omitempty"`
	RunMode        string   `json:"run_mode,omitempty"`
	Pipeline       string   `json:"pipeline,omitempty"`
	// Problem: the settings could not be read, so the other fields say nothing.
	Problem string `json:"problem,omitempty"`
}

// projectSettings reads the settings for get_project. A failed read is said in
// the answer: a missing block would read as "all off".
func (s *Server) projectSettings(ctx context.Context, projectID bson.ObjectID) *ProjectSettingsOut {
	if s.settings == nil {
		return nil
	}
	d, err := s.settings.ForProject(ctx, projectID)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("project settings not read", zap.String("project", projectID.Hex()), zap.Error(err))
		return &ProjectSettingsOut{Problem: "the settings could not be read now: ask again, do not take them for off"}
	}
	if d == nil {
		return &ProjectSettingsOut{}
	}
	return &ProjectSettingsOut{
		ReviewEveryHandOver: d.ReviewEvery, AutoMerge: d.AutoMerge, RequiredChecks: d.RequiredChecks,
		DefaultRepo: d.DefaultRepo, RunMode: d.Mode, Pipeline: d.Pipeline,
	}
}

// WithProjectSettings lets get_project report the project's settings.
func (s *Server) WithProjectSettings(p ProjectSettings) *Server {
	s.settings = p
	return s
}
