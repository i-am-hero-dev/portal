// Package service seals run secrets for runners and serves them back sealed.
//
// The one rule: the plaintext of a value exists only inside Set, between
// the form and the Seal calls. It is never stored, logged, returned or put
// in an error.
package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	projectmodel "iamhero.dev/internal/project/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runsecret/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/sealbox"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Store is the secret storage (the Mongo one in the hub, a fake in tests).
type Store interface {
	Put(ctx context.Context, s *model.Secret) error
	Delete(ctx context.Context, projectID bson.ObjectID, name string) error
	List(ctx context.Context, projectID bson.ObjectID) ([]*model.Secret, error)
	ListFor(ctx context.Context, tenantID, ownerID string, projectID bson.ObjectID) ([]*model.Secret, error)
}

// Runners lists the caller's runners in the session tenant that are not revoked.
type Runners interface {
	ListRunners(ctx context.Context) ([]*runnermodel.Runner, error)
}

// Projects finds a project of the session tenant.
type Projects interface {
	GetByID(ctx context.Context, id string) (*projectmodel.Project, error)
}

// Tasks finds a task (a lease knows only the run's task).
type Tasks interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
}

// maxSecrets bounds a project's names, so a page and a lease reply stay small.
const maxSecrets = 50

// Service manages run secrets.
type Service struct {
	store    Store
	runners  Runners
	projects Projects
	tasks    Tasks
	log      *zap.Logger
	timeFn   func() time.Time
}

// New creates the service.
func New(store Store, runners Runners, projects Projects, tasks Tasks, log *zap.Logger) *Service {
	return &Service{store: store, runners: runners, projects: projects, tasks: tasks, log: log, timeFn: utc.Now}
}

// SetResult says who got the value: the runners it was sealed for, and the
// ones that could not get it because they report no public key (an old
// runner, not yet restarted).
type SetResult struct {
	Sealed  int
	Skipped []string
}

// Set seals value for every runner of the caller that has a public key and
// stores only the sealed blobs, replacing every earlier blob of that name.
// A runner paired later gets nothing until the value is entered again.
func (s *Service) Set(ctx context.Context, projectID, name, value string) (*SetResult, error) {
	if err := model.CheckName(name); err != nil {
		return nil, err
	}
	// A pasted value often ends in a newline; the rest is kept as typed.
	value = strings.TrimRight(value, "\r\n")
	switch {
	case value == "":
		return nil, errx.Validation("the value is empty")
	case len(value) > model.MaxValueBytes:
		return nil, errx.Validation(fmt.Sprintf("the value is over %d bytes", model.MaxValueBytes))
	case strings.ContainsAny(value, "\r\n"):
		return nil, errx.Validation("the value must be a single line")
	case strings.ContainsRune(value, 0):
		return nil, errx.Validation("the value contains a NUL byte; an environment variable cannot")
	}
	p, err := s.projects.GetByID(ctx, projectID)
	if err != nil {
		return nil, err
	}
	existing, err := s.store.List(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	if len(existing) >= maxSecrets && !hasName(existing, name) {
		return nil, errx.Validation(fmt.Sprintf("a project holds at most %d run secrets", maxSecrets))
	}
	rs, err := s.runners.ListRunners(ctx)
	if err != nil {
		return nil, err
	}
	sec := &model.Secret{TenantID: tenant.MustGet(ctx), ProjectID: p.ID, Name: name, Sealed: []model.Sealed{}, UpdatedAt: s.timeFn()}
	res := &SetResult{}
	for _, r := range rs {
		pub, kerr := sealbox.DecodeKey(r.Status.PublicKey)
		if kerr != nil {
			res.Skipped = append(res.Skipped, r.Name)
			continue
		}
		blob, serr := sealbox.Seal(pub, []byte(value))
		if serr != nil {
			return nil, serr // the error names no value
		}
		sec.Sealed = append(sec.Sealed, model.Sealed{RunnerID: r.ID, KeyFP: sealbox.Fingerprint(pub), Blob: blob})
		res.Sealed++
	}
	if res.Sealed == 0 {
		return nil, errx.Validation("no runner has reported a public key yet: update and restart the runner (iamhero install), then enter the value again")
	}
	if err := s.store.Put(ctx, sec); err != nil {
		return nil, err
	}
	logctx.L(ctx, s.log).Info("run secret set", zap.String("project", p.Key), zap.String("name", name), zap.Int("runners", res.Sealed))
	return res, nil
}

func hasName(list []*model.Secret, name string) bool {
	for _, s := range list {
		if s.Name == name {
			return true
		}
	}
	return false
}

// Clear removes a secret.
func (s *Service) Clear(ctx context.Context, projectID, name string) error {
	if err := model.CheckName(name); err != nil {
		return err
	}
	p, err := s.projects.GetByID(ctx, projectID)
	if err != nil {
		return err
	}
	if err := s.store.Delete(ctx, p.ID, name); err != nil {
		return err
	}
	logctx.L(ctx, s.log).Info("run secret cleared", zap.String("project", p.Key), zap.String("name", name))
	return nil
}

// RunnerRef is a runner column of the page.
type RunnerRef struct {
	Name string
	// HasKey is false for a runner that reports no public key yet.
	HasKey bool
}

// Row is one secret of the page: its name and, per runner (same order as
// Overview.Runners), whether a blob sealed for that runner's current key is
// held. It carries no value, and there is none to carry.
type Row struct {
	Name      string
	UpdatedAt time.Time
	Set       []bool
}

// Overview is what the Run secrets page shows.
type Overview struct {
	ProjectID, ProjectName, ProjectKey string
	Runners                            []RunnerRef
	Rows                               []Row
}

// Overview builds the page data of a project.
func (s *Service) Overview(ctx context.Context, projectID string) (*Overview, error) {
	p, err := s.projects.GetByID(ctx, projectID)
	if err != nil {
		return nil, err
	}
	rs, err := s.runners.ListRunners(ctx)
	if err != nil {
		return nil, err
	}
	secs, err := s.store.List(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	o := &Overview{ProjectID: p.ID.Hex(), ProjectName: p.Name, ProjectKey: p.Key}
	fps := make([]string, len(rs))
	for i, r := range rs {
		pub, kerr := sealbox.DecodeKey(r.Status.PublicKey)
		if kerr == nil {
			fps[i] = sealbox.Fingerprint(pub)
		}
		o.Runners = append(o.Runners, RunnerRef{Name: r.Name, HasKey: kerr == nil})
	}
	for _, sec := range secs {
		row := Row{Name: sec.Name, UpdatedAt: sec.UpdatedAt, Set: make([]bool, len(rs))}
		for i, r := range rs {
			if fps[i] != "" {
				_, row.Set[i] = sec.For(r.ID, fps[i])
			}
		}
		o.Rows = append(o.Rows, row)
	}
	return o, nil
}

// SealedFor returns, by name, the blobs sealed for this runner's current
// key for the project of the task, base64 encoded as the lease carries
// them. A runner never gets a blob sealed for another runner or another
// key. The runner picks the names its recipes need.
func (s *Service) SealedFor(ctx context.Context, rn *runnermodel.Runner, taskID bson.ObjectID) (map[string]string, error) {
	pub, err := sealbox.DecodeKey(rn.Status.PublicKey)
	if err != nil {
		return nil, nil //nolint:nilnil,nilerr // a runner without a key has no secrets: a normal answer
	}
	t, err := s.tasks.GetByID(ctx, taskID.Hex())
	if err != nil {
		return nil, fmt.Errorf("task of the run: %w", err)
	}
	secs, err := s.store.ListFor(ctx, rn.TenantID, rn.Owner(), t.ProjectID)
	if err != nil {
		return nil, err
	}
	fp := sealbox.Fingerprint(pub)
	out := map[string]string{}
	for _, sec := range secs {
		if blob, ok := sec.For(rn.ID, fp); ok {
			out[sec.Name] = encode(blob)
		}
	}
	return out, nil
}

// encode is the lease form of a blob.
func encode(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
