package service

import (
	"context"
	"errors"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/gitsha"
)

// githubURL is where the page of a run must be; anything else is not kept.
const githubURL = "https://github.com/"

// CheckFinished keeps how a check, a build or a deploy of a commit of the
// project's default branch ended. A run at any other commit is not kept, nor is the
// check of a library.
// Who may push a workflow to the repo is trusted, as for the checks themselves.
func (s *Service) CheckFinished(ctx context.Context, projectID bson.ObjectID, run *delivery.CheckRun) error {
	if s.cfg.Steps == nil || run.Name == model.LibraryCheck || !model.Ended(run.Conclusion) {
		return nil
	}
	l, err := s.cfg.Lines.Get(ctx, projectID)
	if errors.Is(err, release.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !strings.EqualFold(l.Repo, run.Repo) || !l.WasHead(run.SHA) {
		return nil
	}
	name, sha := model.AboutCommit(run.Name, run.SHA)
	st := &model.Step{ProjectID: projectID, SHA: sha, Name: name, Failed: run.Conclusion != "success", Conclusion: run.Conclusion, At: run.At, SeenAt: s.now()}
	if strings.HasPrefix(run.URL, githubURL) {
		st.URL = run.URL
	}
	if st.Keys, err = s.keysOf(ctx, projectID, sha); err != nil {
		return err
	}
	job := s.logOf(st, run.Repo)
	if err = s.cfg.Steps.Save(ctx, st); err != nil {
		return err
	}
	if job != 0 {
		s.readLog(ctx, st, run.Repo, job)
	}
	if st.Failed || slices.Contains(model.TagRuns(), name) {
		s.changed(ctx, projectID)
	}
	return nil
}

// keysOf are the keys of the project's tasks that have the commit.
func (s *Service) keysOf(ctx context.Context, projectID bson.ObjectID, sha string) ([]string, error) {
	recs, err := s.cfg.Deliveries.WithCommits(ctx, []string{sha})
	if err != nil {
		return nil, err
	}
	var keys []string
	for i := range recs {
		if recs[i].ProjectID == projectID {
			keys = append(keys, recs[i].TaskKey)
		}
	}
	slices.Sort(keys)
	return keys, nil
}

// Status says where a commit of the project is on its way to users; "" is the one
// on production.
func (s *Service) Status(ctx context.Context, projectID bson.ObjectID, sha string) (*release.CommitStatus, error) {
	l, err := s.cfg.Lines.Get(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := &release.CommitStatus{Production: l.Production, SHA: l.Production}
	if sha != "" {
		out.SHA, err = l.Resolve(sha)
		if err != nil && gitsha.Full(sha) {
			return s.byTasks(ctx, projectID, l, sha, err)
		}
		if err != nil {
			return nil, err
		}
	}
	if out.SHA == "" {
		return nil, release.ErrNotFound
	}
	out.Where = l.Where(out.SHA)
	return out, s.fill(ctx, l, out)
}

// byTasks is Status for a commit that was pushed below the head of the branch
// and is not among the commits read: only the tasks remember it, and
// they do not prove where it is. unseen is the answer
// when none does.
func (s *Service) byTasks(ctx context.Context, projectID bson.ObjectID, l *model.Line, sha string, unseen error) (*release.CommitStatus, error) {
	recs, err := s.cfg.Deliveries.WithCommits(ctx, []string{sha})
	if err != nil {
		return nil, err
	}
	for i := range recs {
		if recs[i].ProjectID != projectID {
			continue
		}
		out := &release.CommitStatus{SHA: sha, Production: l.Production, Where: model.WhereUnknown}
		return out, s.fill(ctx, l, out)
	}
	return nil, unseen
}

// fill adds the tasks and the steps of the commit.
func (s *Service) fill(ctx context.Context, l *model.Line, out *release.CommitStatus) (err error) {
	projectID := l.ProjectID
	if out.Tasks, err = s.keysOf(ctx, projectID, out.SHA); err != nil {
		return err
	}
	shipped, err := s.cfg.Deliveries.DeployedAs(ctx, projectID, deliverymodel.EnvProduction, out.SHA)
	if err != nil {
		return err
	}
	for i := range shipped {
		out.Released = append(out.Released, shipped[i].TaskKey)
	}
	if s.cfg.Steps != nil {
		out.Steps, err = s.cfg.Steps.Of(ctx, projectID, out.SHA)
		release.ProveTag(l.Repo, out.Steps)
	}
	return err
}

// lastStep is the newest step of a name, nil when there was none.
func (s *Service) lastStep(ctx context.Context, projectID bson.ObjectID, name string) (*model.Step, error) {
	if s.cfg.Steps == nil {
		return nil, nil //nolint:nilnil // none is an answer
	}
	return s.cfg.Steps.Last(ctx, projectID, name)
}

// lastTag is the last tag and the check before the deploy of its commit, nil when
// there is none. The newest check of all may be about an older commit, run again
// by hand.
func (s *Service) lastTag(ctx context.Context, l *model.Line) (tag, check *model.Step, err error) {
	last, err := s.lastStep(ctx, l.ProjectID, model.StepTag)
	if err != nil || last == nil {
		return nil, nil, err
	}
	steps, err := s.cfg.Steps.Of(ctx, l.ProjectID, last.SHA)
	if err != nil {
		return nil, nil, err
	}
	release.ProveTag(l.Repo, steps)
	for i := range steps {
		switch steps[i].Name {
		case model.StepTag:
			tag = &steps[i]
		case model.StepDeployCheck:
			check = &steps[i]
		}
	}
	return tag, check, nil
}
