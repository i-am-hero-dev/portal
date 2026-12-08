package service

import (
	"context"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/actor"
)

// Inbox captures an item into the inbox of the tenant of ctx.
type Inbox interface {
	Capture(ctx context.Context, content string, source thoughtmodel.ThoughtSource) (*thoughtmodel.Thought, error)
}

// maxIssueBody keeps the inbox item short; the link has the rest. The inbox
// limit is 10000 characters.
const maxIssueBody = 2000

// Issue puts a newly opened issue into the inbox (HERO-96), once per tenant
// even when several of its projects list the repo. Other actions (edited,
// closed, ...) are ignored. A manual redelivery from GitHub of the same
// "opened" event adds the item again; GitHub retries only on our 5xx.
func (s *Service) Issue(ctx context.Context, is delivery.Issue) error {
	if is.Action != "opened" || s.cfg.Inbox == nil {
		return nil
	}
	targets, err := s.targets(ctx, is.Installation, is.Repo)
	if err != nil {
		return err
	}
	content := issueContent(is)
	seen := map[string]bool{}
	for i := range targets {
		tid := targets[i].route.TenantID
		if seen[tid] {
			continue
		}
		seen[tid] = true
		tctx := actor.Set(targets[i].ctx, actor.Actor{ID: "github", Type: actor.TypeSystem, Name: "GitHub: " + is.Repo})
		if _, err := s.cfg.Inbox.Capture(tctx, content, thoughtmodel.SourceWebhook); err != nil {
			return fmt.Errorf("capture issue %s#%d: %w", is.Repo, is.Number, err)
		}
		s.cfg.Logger.Info("delivery: issue to inbox", zap.String("repo", is.Repo), zap.Int("number", is.Number),
			zap.String("project", targets[i].route.ProjectKey))
	}
	return nil
}

// issueContent is the inbox text: the first line becomes the task title
// when the item is processed, the rest its description.
func issueContent(is delivery.Issue) string {
	body := strings.TrimSpace(is.Body)
	if r := []rune(body); len(r) > maxIssueBody {
		body = string(r[:maxIssueBody]) + "…"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s#%d)\n\n%s", strings.TrimSpace(is.Title), is.Repo, is.Number, is.URL)
	if is.Author != "" {
		fmt.Fprintf(&b, " · by @%s", is.Author)
	}
	if body != "" {
		b.WriteString("\n\n" + body)
	}
	return b.String()
}
