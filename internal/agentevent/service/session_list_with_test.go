package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/mocks"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
)

// Only the ids the recent list does not have are read by id, into the same list.
func TestListSessionsWith_ReadsTheOthersByID(t *testing.T) {
	store := mocks.NewRecentSessionStorage(t)
	store.EXPECT().RecentSessions(mock.Anything, mock.Anything, mock.Anything).Return([]model.Session{{SessionID: "recent"}}, nil)
	store.EXPECT().SessionsByIDs(mock.Anything, []string{"older"}).Return([]model.Session{{SessionID: "older"}}, nil).Once()
	list, err := service.NewSessionList(store, nil)
	require.NoError(t, err)

	rows, err := list.ListSessionsWith(t.Context(), []string{"recent", "older"})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, "older", rows[1].SessionID)
	rows, err = list.ListSessionsWith(t.Context(), []string{"recent"})
	require.NoError(t, err)
	assert.Len(t, rows, 1)
}
