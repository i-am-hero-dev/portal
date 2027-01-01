//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"
	"go.uber.org/zap"

	"iamhero.dev/internal/embedding"
	embedtemporal "iamhero.dev/internal/embedding/temporal"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// The ranking starts after the search request was answered: it must look for
// the words of that request, not for what the next one left in its memory.
func TestLookup_RanksTheWordsOfItsOwnRequest(t *testing.T) {
	ses := dockermongo.SharedSession(t, "test_semantic_buffer")
	reused, started := make(chan struct{}), make(chan embedtemporal.SemanticInput, 1)
	tc := mocks.NewClient(t)
	tc.On("ExecuteWorkflow", mock.Anything, mock.Anything, embedtemporal.SemanticWorkflowName, mock.Anything).Return(
		func(_ context.Context, _ client.StartWorkflowOptions, _ any, args ...any) (client.WorkflowRun, error) {
			<-reused
			started <- args[0].(embedtemporal.SemanticInput)
			return nil, nil
		})
	s := embedding.NewSemantic(embedding.NewSemanticCache(ses.Collection("searchSemantic")), nil, tc, "q", "m", zap.NewNop())

	buf := []byte("paint the door")
	_, ready, pending := s.Lookup(tenant.Set(context.Background(), "alice"), unsafe.String(&buf[0], len(buf)))
	require.False(t, ready)
	copy(buf, "##############")
	close(reused)

	var in embedtemporal.SemanticInput
	select {
	case in = <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the ranking was not started")
	}
	require.Equal(t, "paint the door", in.Query)
	require.Equal(t, embedding.SemanticKey("alice", "m", "paint the door"), pending)
	require.Equal(t, pending, in.Key)
}
