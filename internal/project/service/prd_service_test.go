package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/project/service"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// fakePRDStorage keeps the PRD state of one project in memory, with the
// same compare-and-set rules as the Mongo storage.
type fakePRDStorage struct {
	prd        string
	updatedAt  *time.Time
	draft      *model.PRDDraft
	set        []string
	versions   []*model.PRDVersion
	deleted    []bson.ObjectID
	versionErr error
	setErr     error
	clock      time.Time
}

func (f *fakePRDStorage) SetPRD(_ context.Context, p *model.Project, prev *time.Time) error {
	if f.setErr != nil {
		return f.setErr
	}
	if (prev == nil) != (f.updatedAt == nil) || (prev != nil && !prev.Equal(*f.updatedAt)) {
		return project.ErrPRDChanged
	}
	f.prd, f.updatedAt = p.PRD, p.PRDUpdatedAt
	f.set = append(f.set, p.PRD)
	return nil
}

func (f *fakePRDStorage) SetDraft(_ context.Context, _ bson.ObjectID, d *model.PRDDraft) error {
	f.clock = f.clock.Add(time.Second)
	d.ProposedAt = f.clock
	f.draft = d
	return nil
}

func (f *fakePRDStorage) ClearDraft(_ context.Context, _ bson.ObjectID, at time.Time) (bool, error) {
	if f.draft == nil || !f.draft.ProposedAt.Equal(at) {
		return false, nil
	}
	f.draft = nil
	return true, nil
}

func (f *fakePRDStorage) CreateVersion(_ context.Context, v *model.PRDVersion) error {
	if f.versionErr != nil {
		return f.versionErr
	}
	v.ID = bson.NewObjectID()
	f.versions = append(f.versions, v)
	return nil
}

func (f *fakePRDStorage) DeleteVersion(_ context.Context, id bson.ObjectID) error {
	f.deleted = append(f.deleted, id)
	return nil
}

func (f *fakePRDStorage) FindVersions(_ context.Context, _ bson.ObjectID, _ int64) ([]*model.PRDVersion, error) {
	return f.versions, nil
}

func (f *fakePRDStorage) EnsureIndexes(context.Context) error { return nil }

func newPRDService(t *testing.T, current string) (*service.PRDService, *fakePRDStorage) {
	t.Helper()
	store := &fakePRDStorage{prd: current, clock: time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}
	if current != "" {
		at := store.clock
		store.updatedAt = &at
	}
	projects := &mockStorage{findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Project, error) {
		return &model.Project{ID: id, TenantID: "t1", Key: "DEMO", PRD: store.prd, PRDUpdatedAt: store.updatedAt, PRDDraft: store.draft}, nil
	}}
	svc, err := service.NewPRD(service.PRDConfig{Projects: projects, PRD: store, Logger: zap.NewNop()})
	require.NoError(t, err)
	return svc, store
}

// ownerCtx is the owner's web session (what the Goals handlers build).
func ownerCtx() context.Context {
	return project.WithOwnerSession(tenant.Set(context.Background(), "t1"))
}

// base is the PRD token the editor would carry for the current state.
func base(f *fakePRDStorage) string {
	return (&model.Project{PRDUpdatedAt: f.updatedAt}).PRDToken()
}

func TestPRDService_SavePRD_RecordsVersion(t *testing.T) {
	svc, store := newPRDService(t, "old goal")
	p, err := svc.SavePRD(ownerCtx(), bson.NewObjectID().Hex(), "  new goal\r\n", "focus moved", base(store))
	require.NoError(t, err)

	assert.Equal(t, "new goal", p.PRD)
	require.NotNil(t, p.PRDUpdatedAt)
	assert.Equal(t, []string{"new goal"}, store.set)
	require.Len(t, store.versions, 1)
	v := store.versions[0]
	assert.Equal(t, "new goal", v.Text)
	assert.Equal(t, "focus moved", v.Reason)
	assert.Equal(t, "t1", v.ChangedBy)
	assert.Equal(t, string(actor.TypeUser), v.AuthorType)
}

func TestPRDService_SavePRD_SameTextIsNoop(t *testing.T) {
	svc, store := newPRDService(t, "goal")
	_, err := svc.SavePRD(ownerCtx(), bson.NewObjectID().Hex(), "goal\n", "", base(store))
	require.NoError(t, err)
	assert.Empty(t, store.set)
	assert.Empty(t, store.versions)
}

func TestPRDService_SavePRD_AgentRefused(t *testing.T) {
	svc, store := newPRDService(t, "goal")
	ctx := actor.Set(ownerCtx(), actor.Actor{ID: "tok1", Type: actor.TypeAgent, Name: "planner"})
	_, err := svc.SavePRD(ctx, bson.NewObjectID().Hex(), "agent's goal", "", base(store))
	require.ErrorIs(t, err, project.ErrPRDOwnerOnly)
	assert.Empty(t, store.set)
}

func TestPRDService_SavePRD_Validation(t *testing.T) {
	svc, store := newPRDService(t, "")
	id := bson.NewObjectID().Hex()

	_, err := svc.SavePRD(ownerCtx(), id, strings.Repeat("я", model.PRDMaxLen+1), "", base(store))
	require.ErrorIs(t, err, project.ErrPRDTooLong)

	_, err = svc.SavePRD(ownerCtx(), id, "x", strings.Repeat("r", model.PRDReasonMaxLen+1), base(store))
	require.ErrorIs(t, err, project.ErrPRDReasonTooLong)

	_, err = svc.SavePRD(ownerCtx(), "not-an-id", "x", "", base(store))
	require.ErrorIs(t, err, project.ErrProjectNotFound)
}

func TestPRDService_SavePRD_ClearDropsTime(t *testing.T) {
	svc, store := newPRDService(t, "goal")
	p, err := svc.SavePRD(ownerCtx(), bson.NewObjectID().Hex(), "", "dropped", base(store))
	require.NoError(t, err)
	assert.Empty(t, p.PRD)
	assert.Nil(t, p.PRDUpdatedAt)
}

// The version is written first: without it there is no save at all, so
// every PRD in force has its version.
func TestPRDService_SavePRD_VersionFailureStopsSave(t *testing.T) {
	svc, store := newPRDService(t, "")
	store.versionErr = errors.New("mongo down")
	_, err := svc.SavePRD(ownerCtx(), bson.NewObjectID().Hex(), "goal", "", base(store))
	require.Error(t, err)
	assert.Empty(t, store.set)
}

// A failed PRD write takes its version back.
func TestPRDService_SavePRD_SetFailureTakesVersionBack(t *testing.T) {
	svc, store := newPRDService(t, "")
	store.setErr = errors.New("mongo down")
	_, err := svc.SavePRD(ownerCtx(), bson.NewObjectID().Hex(), "goal", "", base(store))
	require.Error(t, err)
	require.Len(t, store.versions, 1)
	assert.Equal(t, []bson.ObjectID{store.versions[0].ID}, store.deleted)
}

// An editor opened on an older PRD cannot overwrite a newer one.
func TestPRDService_SavePRD_StaleEditorRefused(t *testing.T) {
	svc, store := newPRDService(t, "v1")
	stale := base(store)
	id := bson.NewObjectID().Hex()
	_, err := svc.SavePRD(ownerCtx(), id, "v2 from another tab", "", stale)
	require.NoError(t, err)
	_, err = svc.SavePRD(ownerCtx(), id, "v2 from the old tab", "", stale)
	require.ErrorIs(t, err, project.ErrPRDChanged)
	assert.Equal(t, "v2 from another tab", store.prd)
}

// A context without the owner's web session is refused even when the actor
// falls back to "user" (a job or an internal caller with only a tenant).
func TestPRDService_SavePRD_NeedsOwnerSession(t *testing.T) {
	svc, store := newPRDService(t, "")
	_, err := svc.SavePRD(tenant.Set(context.Background(), "t1"), bson.NewObjectID().Hex(), "goal", "", base(store))
	require.ErrorIs(t, err, project.ErrPRDOwnerOnly)
	assert.Empty(t, store.set)
}

func TestNewPRD_ValidatesConfig(t *testing.T) {
	_, err := service.NewPRD(service.PRDConfig{})
	require.Error(t, err)
	var ex *errx.Error
	assert.False(t, errors.As(err, &ex), "config errors are plain, not domain errors")
}

// An untouched section template (headings only) is not a PRD.
func TestPRDService_SavePRD_RefusesHeadingsOnly(t *testing.T) {
	svc, store := newPRDService(t, "")
	_, err := svc.SavePRD(ownerCtx(), bson.NewObjectID().Hex(), "## Why it exists\n\n## Users\n", "", base(store))
	require.ErrorIs(t, err, project.ErrPRDOnlyHeadings)
	assert.Empty(t, store.set)

	_, err = svc.SavePRD(ownerCtx(), bson.NewObjectID().Hex(), "## Why it exists\nComics.", "", base(store))
	require.NoError(t, err)
}
