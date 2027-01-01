// Package testutil holds in-memory fakes of the run secret service's
// dependencies, for service and handler tests (storage itself is tested
// against Mongo only).
package testutil

import (
	"context"
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runsecret/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/sealbox"
)

// Store is a map-backed service.Store (one tenant).
type Store struct {
	mu   sync.Mutex
	Docs map[string]*model.Secret // by project hex + "/" + name
}

// NewStore creates an empty store.
func NewStore() *Store { return &Store{Docs: map[string]*model.Secret{}} }

func key(p bson.ObjectID, name string) string { return p.Hex() + "/" + name }

// Put replaces the secret.
func (s *Store) Put(_ context.Context, sec *model.Secret) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *sec
	s.Docs[key(sec.ProjectID, sec.Name)] = &cp
	return nil
}

// Delete removes the secret.
func (s *Store) Delete(_ context.Context, p bson.ObjectID, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.Docs[key(p, name)]; !ok {
		return errx.NotFound("no such run secret")
	}
	delete(s.Docs, key(p, name))
	return nil
}

// List returns a project's secrets by name.
func (s *Store) List(_ context.Context, p bson.ObjectID) ([]*model.Secret, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*model.Secret
	for _, d := range s.Docs {
		if d.ProjectID == p {
			out = append(out, d)
		}
	}
	for i := range out { // tiny insertion sort: names only
		for j := i; j > 0 && out[j].Name < out[j-1].Name; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

// ListFor ignores the tenant and the owner: the fake holds one of each.
func (s *Store) ListFor(ctx context.Context, _, _ string, p bson.ObjectID) ([]*model.Secret, error) {
	return s.List(ctx, p)
}

// Runners is a fixed runner list.
type Runners struct{ List []*runnermodel.Runner }

// ListRunners returns the list.
func (r Runners) ListRunners(context.Context) ([]*runnermodel.Runner, error) { return r.List, nil }

// Project is the one project the fakes know.
var Project = &projectmodel.Project{ID: bson.NewObjectID(), Name: "Hero", Key: "HERO"}

// Projects knows Project only.
type Projects struct{}

// GetByID finds Project by its hex id.
func (Projects) GetByID(_ context.Context, id string) (*projectmodel.Project, error) {
	if id != Project.ID.Hex() {
		return nil, errx.NotFound("project not found")
	}
	return Project, nil
}

// Tasks puts every task in Project.
type Tasks struct{}

// GetByID returns a task of Project.
func (Tasks) GetByID(_ context.Context, _ string) (*taskmodel.Task, error) {
	return &taskmodel.Task{ProjectID: Project.ID}, nil
}

// NewRunner makes a runner with a fresh key pair; priv opens what is sealed
// for it.
func NewRunner(name string) (r *runnermodel.Runner, pub, priv *[sealbox.KeySize]byte) {
	pub, priv, err := sealbox.GenerateKey()
	if err != nil {
		panic(err) // test helper: the system RNG failed
	}
	r = &runnermodel.Runner{ID: bson.NewObjectID(), TenantID: "owner", Name: name}
	r.Status.PublicKey = sealbox.EncodeKey(pub)
	return r, pub, priv
}
