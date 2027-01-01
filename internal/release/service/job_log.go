package service

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// logOf marks a failed step whose log can be read, so that the orchestrator hears of it
// together with what failed, and returns the id of its job; 0 = there is none.
func (s *Service) logOf(st *model.Step, repo string) int64 {
	if s.cfg.ReadLog == nil || !st.Failed {
		return 0
	}
	job := model.JobOf(repo, st.URL)
	if job != 0 {
		st.Log, st.SeenAt = model.LogReading, s.now().Add(model.LogWait)
	}
	return job
}

// readLog starts the read of the log of st. When it does not start, the failure is told
// without it.
func (s *Service) readLog(ctx context.Context, st *model.Step, repo string, job int64) {
	in := &release.JobLog{TenantID: tenant.Get(ctx), ProjectID: st.ProjectID, Repo: repo, Job: job, SHA: st.SHA, Name: st.Name, At: st.At}
	err := s.cfg.ReadLog(ctx, in)
	if err == nil {
		return
	}
	log := logctx.L(ctx, s.cfg.Logger).With(zap.String("repo", repo), zap.Int64("job", job))
	log.Warn("release: log of a failed job not read", zap.Error(err))
	unread := *st
	unread.Log = model.LogUnread
	if err = s.cfg.Steps.LogRead(ctx, &unread, s.now()); err != nil {
		log.Warn("release: failed job is told later", zap.Error(err)) // when LogWait is over
	}
}
