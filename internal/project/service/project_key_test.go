package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/errx"
)

func createWith(t *testing.T, store *mockStorage) (*model.Project, error) {
	t.Helper()
	return newTestService(t, store, &mockPublisher{}).Create(tenantCtx("test-tenant"), &project.CreateInput{Name: "Demo"})
}

func TestService_Create_FirstFreeKey(t *testing.T) {
	p, err := createWith(t, &mockStorage{usedKeys: map[string]bool{"DEMO": true, "DEMO2": true, "DEMO4": true}})
	require.NoError(t, err)
	assert.Equal(t, "DEMO3", p.Key)
}

func TestService_Create_NoFreeKey(t *testing.T) {
	used := map[string]bool{}
	for _, key := range model.KeyCandidates("DEMO") {
		used[key] = true
	}
	_, err := createWith(t, &mockStorage{usedKeys: used})
	assert.Equal(t, 409, errx.HTTPStatus(err))
}

// Another request takes the free key between the look and the write.
func TestService_Create_KeyTakenMeanwhile(t *testing.T) {
	store := &mockStorage{usedKeys: map[string]bool{}}
	store.createFn = func(_ context.Context, p *model.Project) error {
		if p.Key == "DEMO" {
			store.usedKeys["DEMO"] = true
			return errx.Conflict("taken")
		}
		return nil
	}
	p, err := createWith(t, store)
	require.NoError(t, err)
	assert.Equal(t, "DEMO2", p.Key)
}

// A taken name is said as such, without a try of every key.
func TestService_Create_TakenName(t *testing.T) {
	calls := 0
	_, err := createWith(t, &mockStorage{createFn: func(context.Context, *model.Project) error {
		calls++
		return errx.Conflict("project with this name already exists")
	}})
	assert.ErrorContains(t, err, "name already exists")
	assert.LessOrEqual(t, calls, 2)
}
