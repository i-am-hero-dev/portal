package service

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

const maxReason = 300

var errNoCommit = errx.Validation("no single commit after production starts with this sha (7 characters or more); a new commit is known a few seconds after its push")

// Hold keeps a commit after production, and all commits after it, off
// production until somebody clears the hold.
func (s *Service) Hold(ctx context.Context, projectID bson.ObjectID, sha, reason string) (*model.Mark, error) {
	return s.mark(ctx, projectID, &model.Mark{Kind: model.KindHold, SHA: sha, Reason: reason})
}

// Approve lets a commit after production ship without an ok verdict. It says
// nothing about the commit's task.
func (s *Service) Approve(ctx context.Context, projectID bson.ObjectID, sha, reason string) (*model.Mark, error) {
	return s.mark(ctx, projectID, &model.Mark{Kind: model.KindApproval, SHA: sha, Reason: reason})
}

// ApproveTask is Approve for the owner on the page of a task: it accepts the work
// of the task up to the commit, so its earlier commits ship too, also those that a
// review sent back before. For a commit that Standing.TakesTask leaves out it is
// about the commit alone. wide is which of the two the owner confirmed; when it is
// the other one by now, nothing is stored. The answer is the state with the approval.
func (s *Service) ApproveTask(ctx context.Context, projectID bson.ObjectID, sha, taskKey string, wide bool) (*release.State, error) {
	f, err := s.facts(ctx, projectID)
	if errors.Is(err, release.ErrNotFound) {
		return nil, errNoCommit
	}
	if err != nil {
		return nil, err
	}
	at := f.Line.Find(strings.TrimSpace(sha))
	if at < 0 {
		return nil, errNoCommit
	}
	if f.TakesTask(at, taskKey) != wide {
		return nil, release.ErrOtherScope
	}
	m := &model.Mark{Kind: model.KindApproval, SHA: f.Line.Commits[at].SHA, Reason: "approved on the page of " + taskKey}
	if wide {
		m.TaskKey = taskKey
		m.Reason += ", with the task's earlier commits it is built on"
	}
	if err = s.add(ctx, projectID, f.Line.Repo, m); err != nil {
		return nil, err
	}
	f.Marks = append(f.Marks, *m)
	return s.state(ctx, projectID, f)
}

// mark stores m, which has its kind, commit and reason, as set by the caller.
func (s *Service) mark(ctx context.Context, projectID bson.ObjectID, m *model.Mark) (*model.Mark, error) {
	if err := oneLine(m); err != nil {
		return nil, err
	}
	full, repo, err := s.commit(ctx, projectID, m.SHA)
	if err != nil {
		return nil, err
	}
	m.SHA = full
	if err = s.add(ctx, projectID, repo, m); err != nil {
		return nil, err
	}
	return m, nil
}

// oneLine puts the reason of a mark on one line and refuses one that is empty or too long.
func oneLine(m *model.Mark) error {
	m.Reason = strings.Join(strings.Fields(m.Reason), " ")
	if m.Reason == "" || utf8.RuneCountInString(m.Reason) > maxReason {
		return errx.Validation("say why, in up to 300 characters")
	}
	return nil
}

// add stores a mark on a commit that is known to be after production.
func (s *Service) add(ctx context.Context, projectID bson.ObjectID, repo string, m *model.Mark) error {
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	m.ProjectID, m.At, m.ByID, m.ByName, m.ByType = projectID, s.now(), who.ID, who.Name, who.Type
	if err := s.cfg.Marks.Add(ctx, m); err != nil {
		return err
	}
	logctx.L(ctx, s.cfg.Logger).Info("release: commit marked", zap.String("kind", m.Kind), zap.String("sha", m.SHA), zap.String("by", who.ID))
	s.marked(ctx, projectID, repo)
	return nil
}

// commit is the full sha of the commit after production that starts with sha, and
// the repo of the line.
func (s *Service) commit(ctx context.Context, projectID bson.ObjectID, sha string) (full, repo string, err error) {
	l, err := s.cfg.Lines.Get(ctx, projectID)
	if errors.Is(err, release.ErrNotFound) {
		return "", "", errNoCommit
	}
	if err != nil {
		return "", "", err
	}
	at := l.Find(strings.TrimSpace(sha))
	if at < 0 {
		return "", "", errNoCommit
	}
	return l.Commits[at].SHA, l.Repo, nil
}

// ClearOfAgent is Clear for an orchestrator run: it ends only what an agent set,
// and answers ErrPersonsMark for the rest. Who set a mark never changes, so
// reading it first is safe.
func (s *Service) ClearOfAgent(ctx context.Context, projectID bson.ObjectID, markID string) (*model.Mark, error) {
	id, err := bson.ObjectIDFromHex(strings.TrimSpace(markID))
	if err != nil {
		return nil, release.ErrNoMark
	}
	m, err := s.cfg.Marks.Get(ctx, projectID, id)
	if err != nil {
		return nil, err
	}
	if !m.OfAgent() {
		return nil, release.ErrPersonsMark
	}
	return s.Clear(ctx, projectID, markID)
}

// Clear ends a hold or withdraws an approval. The record keeps who set it and who cleared it.
func (s *Service) Clear(ctx context.Context, projectID bson.ObjectID, markID string) (*model.Mark, error) {
	id, err := bson.ObjectIDFromHex(strings.TrimSpace(markID))
	if err != nil {
		return nil, release.ErrNoMark
	}
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	m, err := s.cfg.Marks.Get(ctx, projectID, id)
	if err != nil {
		return nil, err
	}
	if m.Kind == model.KindApproval && who.Type != actor.TypeAgent {
		m, err = s.withdraw(ctx, m, &who)
	} else {
		m, err = s.cfg.Marks.Clear(ctx, projectID, id, &who, s.now(), false)
	}
	if err != nil {
		return nil, err
	}
	logctx.L(ctx, s.cfg.Logger).Info("release: mark cleared", zap.String("kind", m.Kind), zap.String("sha", m.SHA), zap.String("by", who.ID))
	s.markedOnLine(ctx, projectID)
	return m, nil
}

// markedOnLine is marked for a caller that has not read the line of the project.
func (s *Service) markedOnLine(ctx context.Context, projectID bson.ObjectID) {
	l, err := s.cfg.Lines.Get(ctx, projectID)
	if err != nil {
		s.changed(ctx, projectID)
		logctx.L(ctx, s.cfg.Logger).Warn("release: branch not read after a mark", zap.Error(err))
		return
	}
	s.marked(ctx, projectID, l.Repo)
}

// marked tells the open pages, and has the branch read: another commit may be
// the one to build now. A person waits for the answer, the read does not.
func (s *Service) marked(ctx context.Context, projectID bson.ObjectID, repo string) {
	s.changed(ctx, projectID)
	if s.cfg.RefreshLater != nil {
		s.cfg.RefreshLater(ctx, repo)
		return
	}
	s.refresh(ctx, repo)
}
