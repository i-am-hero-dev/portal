package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func (m *mockStorage) DisplayNames(ctx context.Context, ids []string) (map[string]string, error) {
	args := m.Called(ctx, ids)
	names, _ := args.Get(0).(map[string]string)
	return names, args.Error(1)
}

// One read for all of them, and a failed one is told.
func TestDisplayNames(t *testing.T) {
	st, broken := new(mockStorage), errors.New("no database")
	st.On("DisplayNames", t.Context(), []string{"alice", "bob"}).Return(map[string]string{"alice": "Alice"}, nil).Once()
	st.On("DisplayNames", t.Context(), []string{"carol"}).Return(nil, broken).Once()
	s := &Service{storage: st}

	names, err := s.DisplayNames(t.Context(), []string{"alice", "bob"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"alice": "Alice"}, names)
	_, err = s.DisplayNames(t.Context(), []string{"carol"})
	require.ErrorIs(t, err, broken)
	st.AssertExpectations(t)
}
