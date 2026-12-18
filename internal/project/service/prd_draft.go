// Package service — prd_draft.go handles PRD drafts: an agent proposes, the
// owner accepts or rejects. This keeps the PRD the owner's word while the
// goals interview (an agent session) can still write the text.
package service

import (
	"context"
	"strings"
	"unicode/utf8"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// ProposePRD stores a draft; a newer draft replaces the older one.
func (s *PRDService) ProposePRD(ctx context.Context, projectID, text, note string) (*model.Project, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	note = strings.TrimSpace(note)
	if text == "" {
		return nil, project.ErrPRDDraftEmpty
	}
	if err := checkPRDText(text, note); err != nil {
		return nil, err
	}
	p, err := s.find(ctx, projectID)
	if err != nil {
		return nil, err
	}
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	d := &model.PRDDraft{Text: text, Note: note, ProposedBy: who.ID, AuthorType: string(who.Type), AuthorName: who.Name}
	if err := s.prd.SetDraft(ctx, p.ID, d); err != nil {
		return nil, err
	}
	p.PRDDraft = d
	return p, nil
}

// AcceptPRDDraft saves the draft named by token as the PRD (owner check,
// version record and no-op on equal text as in SavePRD); the version reason
// says the text came from a draft. The draft is then cleared only if it is
// still the same one, so a newer proposal is never lost unseen.
func (s *PRDService) AcceptPRDDraft(ctx context.Context, projectID, token string) (*model.Project, error) {
	who, p, err := s.ownerDraft(ctx, projectID, token)
	if err != nil {
		return nil, err
	}
	d := p.PRDDraft
	reason := "accepted draft"
	if d.AuthorName != "" {
		reason += " from " + d.AuthorName
	}
	if d.Note != "" {
		reason += ": " + d.Note
	}
	reason = truncateRunes(reason, model.PRDReasonMaxLen)
	saved := p
	if d.Text != p.PRD {
		if saved, err = s.write(ctx, p, who, d.Text, reason); err != nil {
			return nil, err
		}
	}
	if _, err := s.prd.ClearDraft(ctx, p.ID, d.ProposedAt); err != nil {
		return nil, err
	}
	saved.PRDDraft = nil
	return saved, nil
}

// RejectPRDDraft drops the draft named by token; the PRD stays as it is.
func (s *PRDService) RejectPRDDraft(ctx context.Context, projectID, token string) (*model.Project, error) {
	_, p, err := s.ownerDraft(ctx, projectID, token)
	if err != nil {
		return nil, err
	}
	cleared, err := s.prd.ClearDraft(ctx, p.ID, p.PRDDraft.ProposedAt)
	if err != nil {
		return nil, err
	}
	if !cleared {
		return nil, project.ErrPRDDraftChanged
	}
	p.PRDDraft = nil
	return p, nil
}

// ownerDraft loads the project for an owner action on the draft the owner
// saw (token); a missing or different draft is refused.
func (s *PRDService) ownerDraft(ctx context.Context, projectID, token string) (actor.Actor, *model.Project, error) {
	who, err := ownerActor(ctx)
	if err != nil {
		return who, nil, err
	}
	p, err := s.find(ctx, projectID)
	if err != nil {
		return who, nil, err
	}
	if p.PRDDraft == nil {
		return who, nil, project.ErrPRDNoDraft
	}
	if token != p.PRDDraft.Token() {
		return who, nil, project.ErrPRDDraftChanged
	}
	return who, p, nil
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
