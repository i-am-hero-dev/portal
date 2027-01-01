// Package service — prd_service.go saves and lists project PRDs.
package service

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ project.PRDService = (*PRDService)(nil)

// PRDConfig holds the PRD service dependencies.
type PRDConfig struct {
	// Projects resolves the project, which also enforces tenant and area access.
	Projects project.Storage
	PRD      project.PRDStorage
	Logger   *zap.Logger
}

// Validate checks that all dependencies are set.
func (c PRDConfig) Validate() error {
	var errs []error
	if c.Projects == nil {
		errs = append(errs, errors.New("projects storage is required"))
	}
	if c.PRD == nil {
		errs = append(errs, errors.New("prd storage is required"))
	}
	if c.Logger == nil {
		errs = append(errs, errors.New("logger is required"))
	}
	return errors.Join(errs...)
}

// PRDService implements project.PRDService.
type PRDService struct {
	projects project.Storage
	prd      project.PRDStorage
	log      *zap.Logger
}

// NewPRD creates the PRD service.
func NewPRD(cfg PRDConfig) (*PRDService, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &PRDService{projects: cfg.Projects, prd: cfg.PRD, log: cfg.Logger}, nil
}

// SavePRD replaces the PRD and records a version. Only the owner signed in
// to the web app may do it: an agent token is refused, so an agent that
// drifted cannot rewrite the goal to match its own work. base is the
// PRDToken the editor was opened on.
func (s *PRDService) SavePRD(ctx context.Context, projectID, text, reason, base string) (*model.Project, error) {
	who, err := ownerActor(ctx)
	if err != nil {
		return nil, err
	}
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	reason = strings.TrimSpace(reason)
	if err = checkPRDText(text, reason); err != nil {
		return nil, err
	}
	p, err := s.find(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if base != p.PRDToken() {
		return nil, project.ErrPRDChanged
	}
	// Re-saving the same text would add an empty version to the history.
	if text == p.PRD {
		return p, nil
	}
	return s.write(ctx, p, who, text, reason)
}

// write records the version first and then sets the PRD, so every saved PRD
// has its version; if the set fails (a save from another tab won), the
// version is taken back.
func (s *PRDService) write(ctx context.Context, p *model.Project, who actor.Actor, text, reason string) (*model.Project, error) {
	prev := p.PRDUpdatedAt
	v := &model.PRDVersion{
		TenantID: tenant.MustGet(ctx), ProjectID: p.ID, Text: text, Reason: reason,
		ChangedBy: who.ID, AuthorType: string(who.Type), AuthorName: who.Name,
	}
	if err := s.prd.CreateVersion(ctx, v); err != nil {
		return nil, err
	}
	p.PRD = text
	p.PRDUpdatedAt = nil
	if text != "" {
		now := utc.Now().Truncate(time.Millisecond) // what Mongo keeps; see PRDToken
		p.PRDUpdatedAt = &now
	}
	if err := s.prd.SetPRD(ctx, p, prev); err != nil {
		if derr := s.prd.DeleteVersion(ctx, v.ID); derr != nil {
			logctx.L(ctx, s.log).Error("take back prd version failed", zap.Error(derr), zap.String("project", p.Key))
		}
		return nil, err
	}
	return p, nil
}

// ownerActor returns the actor of an owner action: a person in the owner's
// web session (see project.WithOwnerSession), never a token or a job.
func ownerActor(ctx context.Context) (actor.Actor, error) {
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	if who.Type != actor.TypeUser || !project.IsOwnerSession(ctx) {
		return actor.Actor{}, project.ErrPRDOwnerOnly
	}
	return who, nil
}

// PRDVersions lists versions newest first; the project lookup checks access.
// It returns up to PRDVersionsShown+1: the extra one is only the diff base.
func (s *PRDService) PRDVersions(ctx context.Context, projectID string) ([]*model.PRDVersion, error) {
	p, err := s.find(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return s.prd.FindVersions(ctx, p.ID, model.PRDVersionsShown+1)
}

// LatestPRDVersion returns the newest version of the project's PRD, or nil
// when the PRD was never saved. get_project shows where the PRD in force came
// from, and reading one version is far cheaper than the whole history.
func (s *PRDService) LatestPRDVersion(ctx context.Context, projectID string) (*model.PRDVersion, error) {
	p, err := s.find(ctx, projectID)
	if err != nil {
		return nil, err
	}
	vs, err := s.prd.FindVersions(ctx, p.ID, 1)
	if err != nil || len(vs) == 0 {
		return nil, err
	}
	return vs[0], nil
}

// checkPRDText validates a PRD and its note. An empty text is allowed (it
// clears the PRD); a text with headings only is not, see ErrPRDOnlyHeadings.
func checkPRDText(text, note string) error {
	if utf8.RuneCountInString(text) > model.PRDMaxLen {
		return project.ErrPRDTooLong
	}
	if utf8.RuneCountInString(note) > model.PRDReasonMaxLen {
		return project.ErrPRDReasonTooLong
	}
	if text != "" && onlyHeadings(text) {
		return project.ErrPRDOnlyHeadings
	}
	return nil
}

// onlyHeadings reports whether every non-blank line is a markdown heading.
func onlyHeadings(text string) bool {
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			return false
		}
	}
	return true
}

func (s *PRDService) find(ctx context.Context, projectID string) (*model.Project, error) {
	oid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return nil, project.ErrProjectNotFound
	}
	p, err := s.projects.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	if p.DeletedAt != nil {
		return nil, project.ErrProjectNotFound
	}
	return p, nil
}
