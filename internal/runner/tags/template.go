package tags

import (
	"context"
	"regexp"
	"strings"

	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Template is the tag key that picks a run's template (HERO-286):
// `template:<name>`. It wins over .iamhero/run.yaml and the repo's stack.
const Template = "template"

// ownerName is how tag history names a change by the owner (not an agent
// token): see task service actorName.
const ownerName = "you"

// repeatName is how tag history names a tag copied to a repeat occurrence.
const repeatName = "repeat"

var templateNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// RunTemplate returns the template the task's tag names ("" without one).
// The tag must be the owner's: a template replaces the repo's own checks,
// so an agent (or a webhook) tagging the task must not be able to pick a
// weaker one. A tag the owner did not set is refused, with the reason.
func RunTemplate(t *taskmodel.Task) (string, error) {
	name := ""
	for _, tg := range t.Tags {
		if tg.Key != Template {
			continue
		}
		if name != "" {
			return "", errx.Validation("the task has more than one template: tag")
		}
		name = strings.ToLower(tg.Value)
	}
	if name == "" {
		return "", nil
	}
	if !templateNameRe.MatchString(name) {
		return "", errx.Validation("template:" + name + " is not a template name")
	}
	by := ""
	for _, c := range t.TagHistory {
		if c.Key == Template && !c.Removed && strings.EqualFold(c.Value, name) {
			by = c.By
		}
	}
	// A repeating task's next occurrence gets its tags copied ("repeat");
	// they count when the owner approved this template on the task.
	if by == repeatName && t.RunApproval != nil && t.RunApproval.Template == name {
		by = ownerName
	}
	if by != ownerName {
		who := by
		if who == "" {
			who = "someone else"
		}
		return "", errx.Forbidden("template:" + name + " was tagged by " + who + "; tag it yourself to run with that template")
	}
	return name, nil
}

// TemplateLister lists the tenant's templates (built-ins merged with the
// owner's own), as the verify-templates storage does.
type TemplateLister interface {
	List(ctx context.Context, project string) ([]proto.VerifyTemplate, error)
}

// CheckTemplate refuses a template name the tenant has no template for,
// naming the ones it has. Used when the tag is set (so the owner sees the
// mistake at once) and again when a run is queued (the template may have
// been removed since).
func CheckTemplate(ctx context.Context, l TemplateLister, project, name string) error {
	_, err := FindTemplate(ctx, l, project, name)
	return err
}

// FindTemplate returns the template a task of project gets under name
// (nil without a lister or a name); an unknown name is the CheckTemplate
// refusal.
func FindTemplate(ctx context.Context, l TemplateLister, project, name string) (*proto.VerifyTemplate, error) {
	if l == nil || name == "" {
		return nil, nil //nolint:nilnil // no template asked for, or nothing to check against
	}
	list, err := l.List(ctx, project)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(list))
	for i := range list {
		if list[i].Name == name {
			return &list[i], nil
		}
		names = append(names, list[i].Name)
	}
	return nil, errx.Validation("no template " + name + "; templates: " + strings.Join(names, ", "))
}

// checkTemplateTag is the tag-time check of template: values.
func checkTemplateTag(ctx context.Context, l TemplateLister, project string, tag taskmodel.TagPair) error {
	name := strings.ToLower(tag.Value)
	if name == "" {
		return errx.Validation("template: needs a value, the template name, e.g. template:go")
	}
	if !templateNameRe.MatchString(name) {
		return errx.Validation("template:" + tag.Value + " is not a template name")
	}
	return CheckTemplate(ctx, l, project, name)
}

// ProjectOf is the project key of a task key (the part before the dash).
func ProjectOf(taskKey string) string {
	p, _, _ := strings.Cut(taskKey, "-")
	return p
}
