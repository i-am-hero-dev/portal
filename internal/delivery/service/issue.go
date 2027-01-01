package service

import (
	"context"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// Inbox captures an item into the inbox of the tenant of ctx.
type Inbox interface {
	Capture(ctx context.Context, content string, source thoughtmodel.ThoughtSource) (*thoughtmodel.Thought, error)
}

// maxInboxBody keeps the inbox item short; the link has the rest. The inbox
// limit is 10000 characters.
const maxInboxBody = 2000

// inboxItem is a new issue or pull request on its way to the inbox.
type inboxItem struct {
	kind         string // "issue" or "PR", for the log
	installation int64
	repo         string
	number       int
	title        string
	body         string
	url          string
	author       string
}

// Issue puts a newly opened issue into the inbox (HERO-96). Other actions
// (edited, closed, ...) are ignored. A manual redelivery from GitHub of the
// same "opened" event adds the item again; GitHub does not retry by itself.
func (s *Service) Issue(ctx context.Context, is delivery.Issue) error {
	if is.Action != "opened" {
		return nil
	}
	return s.toInbox(ctx, inboxItem{
		kind: "issue", installation: is.Installation, repo: is.Repo, number: is.Number,
		title: is.Title, body: is.Body, url: is.URL, author: is.Author,
	})
}

// toInbox captures the item once into the inbox of every tenant the App
// installation is bound to and that takes the repo (see inboxTenants).
func (s *Service) toInbox(ctx context.Context, it inboxItem) error {
	if s.cfg.Inbox == nil {
		return nil
	}
	log := s.cfg.Logger.With(zap.String("kind", it.kind), zap.String("repo", it.repo), zap.Int("number", it.number),
		zap.String("author", it.author))
	if skipAuthor(it.repo, it.author) {
		logctx.L(ctx, log).Info("delivery: own or bot item, not sent to inbox")
		return nil
	}
	bound, err := s.cfg.Installs.Tenants(ctx, it.installation)
	if err != nil {
		return fmt.Errorf("installation tenants: %w", err)
	}
	if len(bound) == 0 {
		logctx.L(ctx, log).Info("delivery: installation not bound to a tenant, not sent to inbox", zap.Int64("installation", it.installation))
		return nil
	}
	takers, err := s.inboxTenants(ctx, bound, it.installation, it.repo)
	if err != nil {
		return err
	}
	if len(takers) < len(bound) {
		logctx.L(ctx, log).Info("delivery: repo is in no project of a shared tenant, or its GitHub connection owner did not allow it: not sent to its inbox", zap.Int("skipped", len(bound)-len(takers)))
	}
	content := inboxContent(it)
	for _, tid := range takers {
		tctx := actor.Set(tenant.Set(ctx, tid), actor.Actor{ID: "github", Type: actor.TypeSystem, Name: "GitHub: " + it.repo})
		if _, err := s.cfg.Inbox.Capture(tctx, content, thoughtmodel.SourceWebhook); err != nil {
			return fmt.Errorf("capture %s %s#%d: %w", it.kind, it.repo, it.number, err)
		}
		logctx.L(tctx, log).Info("delivery: sent to inbox", zap.String("tenant", tid))
	}
	return nil
}

// skipAuthor says whether the item is the owner's own work or a bot's: those
// are not something the owner needs to be told about. The repo owner is the
// part of "owner/name" before the slash (an org repo has the org there, so a
// person's PR into an org repo still comes through).
func skipAuthor(repo, author string) bool {
	if strings.HasSuffix(author, "[bot]") {
		return true
	}
	owner, _, _ := strings.Cut(repo, "/")
	return author != "" && strings.EqualFold(owner, author)
}

// inboxContent is the inbox text: the first line becomes the task title
// when the item is processed, the rest its description.
func inboxContent(it inboxItem) string {
	body := strings.TrimSpace(it.body)
	if r := []rune(body); len(r) > maxInboxBody {
		body = string(r[:maxInboxBody]) + "…"
	}
	prefix := ""
	if it.kind == "PR" {
		prefix = "PR: "
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s%s (%s#%d)\n\n%s", prefix, strings.TrimSpace(it.title), it.repo, it.number, it.url)
	if it.author != "" {
		fmt.Fprintf(&b, " · by @%s", it.author)
	}
	if body != "" {
		b.WriteString("\n\n")
		b.WriteString(body)
	}
	return b.String()
}
