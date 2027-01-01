package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/tenant"
)

// workOf returns the tasks whose work a pushed commit is by its title. On the branch of a
// task the others that a title names are most often only mentioned.
func workOf(message, projectKey string, onTaskBranch bool) []string {
	if keys := taskkey.OfCommit(message, projectKey); len(keys) == 0 || !onTaskBranch {
		return keys
	}
	return taskkey.OfWork(message, projectKey)
}

// prLister reads the records with a pull request.
type prLister interface {
	// WithPRsAnywhere returns the records of all tenants that have a pull request:
	// tenant, project, task and pull requests only.
	WithPRsAnywhere(ctx context.Context) ([]model.Delivery, error)
}

// UntieStray takes out of all records the pull requests that only their title tied to
// the task. An open or a merged one is read first (delivery.PRTasks): a commit in it can be
// the work of the task, which then waits for it, or landed with it. It runs at each start of the hub, for
// the hub before may still have tied one, and an event of an open one can be lost.
func (s *Service) UntieStray(ctx context.Context) error {
	st, ok := s.cfg.Storage.(prLister)
	if !ok {
		return errors.New("this storage cannot list records with a pull request")
	}
	list, err := st.WithPRsAnywhere(ctx)
	if err != nil {
		return err
	}
	var failed error
	untied, read := 0, map[string]bool{}
	for i := range list {
		d := &list[i]
		of := tenant.Set(ctx, d.TenantID)
		failed = errors.Join(failed, s.readOpen(of, d, read))
		if !d.Drop(func(p *model.PR) bool { return s.strayNow(d, p) }) {
			continue
		}
		if err = s.untie(of, d); err != nil {
			failed = errors.Join(failed, fmt.Errorf("untie the pull requests of %s: %w", d.TaskKey, err))
			continue
		}
		untied++
	}
	logctx.L(ctx, s.cfg.Logger).Info("delivery: pull requests of other tasks untied", zap.Int("tasks", untied), zap.Int("read", len(read)), zap.Error(failed))
	return failed
}

// strayNow: p is stray, and nobody has to read it before that is sure. A merged one is
// never sure here: it may be the only merge of the task, tied before commits were read, so
// it stays until a read takes it out.
func (s *Service) strayNow(d *model.Delivery, p *model.PR) bool {
	return d.StrayPR(p) && p.State != model.PRMerged && !s.reads(d, p)
}

// reads: p has to be read by a start, as an open one, as one whose end was told while
// nobody proved yet that the work of the task went in with it, or as an ended one that
// only an old title may have tied: it can say closed for a merge whose commits could not
// be read. A merged one is read also from a fork, for somebody
// of the repo took it in.
func (s *Service) reads(d *model.Delivery, p *model.PR) bool {
	unproven := p.State == model.PRClosed && (p.Work != "" || d.StrayPR(p)) // or closed for good, which the record does not tell apart
	old := p.State == model.PRMerged && d.StrayPR(p)
	return s.prTasks != nil && (old || (p.State == model.PROpen || unproven) && !p.Fork)
}

// readOpen has the pull requests of the record read that need it (reads), each once.
func (s *Service) readOpen(ctx context.Context, d *model.Delivery, read map[string]bool) error {
	project, _, ok := strings.Cut(d.TaskKey, "-")
	if !ok {
		return nil
	}
	var failed error
	for i := range d.PRs {
		p := &d.PRs[i]
		id := fmt.Sprintf("%s/%s#%d", d.ProjectID.Hex(), strings.ToLower(p.Repo), p.Number)
		if !s.reads(d, p) || read[id] {
			continue
		}
		read[id] = true
		if err := s.prTasks.Read(ctx, d.ProjectID, project, p); err != nil {
			failed = errors.Join(failed, fmt.Errorf("read the commits of pull request #%d: %w", p.Number, err))
		}
	}
	return failed
}

// untie takes the stray pull requests out of one record.
func (s *Service) untie(ctx context.Context, of *model.Delivery) error {
	return delivery.Untie(ctx, s.mergeLooks, s.strayNow, func(fn func(*model.Delivery) bool) (*model.Delivery, error) {
		d, saved, err := delivery.Change(ctx, s.cfg.Storage, of, s.timed(fn))
		if saved {
			s.announce(ctx, d)
		}
		return d, err
	})
}

// settleCopies has the tasks with a commit in pr stop waiting for it now that it is
// closed or merged. That holds also when its commits cannot be read. Whether their work
// went in is what the read tells, and only after it such a task is looked at.
func (s *Service) settleCopies(t *target, pr *model.PR) error {
	recs, err := s.cfg.Storage.WithPR(t.ctx, t.route.ProjectID, pr.Number)
	if err != nil {
		return fmt.Errorf("find the tasks with a commit in a pull request: %w", err)
	}
	var failed error
	for i := range recs {
		if p := recs[i].FindPR(pr.Repo, pr.Number); p == nil || p.Work == "" {
			continue
		}
		d, _, err := delivery.Change(t.ctx, s.cfg.Storage, &recs[i], s.timed(func(d *model.Delivery) bool {
			return d.SettlePR(pr.Repo, pr.Number, pr.Live(), "", s.now())
		}))
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		s.announce(t.ctx, d)
	}
	return failed
}
