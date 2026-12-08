package service

import (
	"context"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/tags"
	taskmodel "iamhero.dev/internal/task/model"
)

// SetTemplates lets queueing re-check a task's template: tag against the
// tenant's templates (HERO-286): one removed since the tag was set is
// refused before a run starts, not after the agent worked.
func (s *Runs) SetTemplates(l tags.TemplateLister) { s.templates = l }

// applyTemplate puts the task's owner-set template on the run (nothing
// without a tag), checked to exist, as it is now.
func (s *Runs) applyTemplate(ctx context.Context, t *taskmodel.Task, r *model.Run) error {
	name, err := tags.RunTemplate(t)
	if err != nil || name == "" {
		return err
	}
	tpl, err := tags.FindTemplate(ctx, s.templates, tags.ProjectOf(t.Key), name)
	if err != nil {
		return err
	}
	r.Template = name
	if tpl != nil {
		r.TemplateVersion, r.TemplateLevel = tpl.Version, tpl.Level
		r.TemplateSecrets, r.TemplateHosts = tpl.Secrets, tpl.Hosts
	}
	return nil
}
