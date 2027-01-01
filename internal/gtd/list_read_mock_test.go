package gtd_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/gtd"
	gtdmocks "iamhero.dev/internal/gtd/mocks"
	projectmocks "iamhero.dev/internal/project/mocks"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

type listReadTasks struct {
	*taskmocks.Service
	*taskmocks.ListWorkingSet
}

// A view that shows rows reads no long texts in any view: closed tasks come with
// their titles only where they are shown, descriptions only for a search. The
// complete read, which the task mock does not expect, is never made.
func TestListView_ReadsNoLongTexts(t *testing.T) {
	tasks := listReadTasks{taskmocks.NewService(t), taskmocks.NewListWorkingSet(t)}
	projects, holds := projectmocks.NewService(t), gtdmocks.NewTagHoldStorage(t)
	svc, err := gtd.New(tasks, projects, gtdmocks.NewStorage(t), holds, zap.NewNop())
	require.NoError(t, err)
	projects.EXPECT().List(mock.Anything).Return(nil, nil)
	holds.EXPECT().OnHold(mock.Anything).Return(nil, nil)

	for _, tc := range []struct {
		filter gtd.Filter
		need   taskmodel.ListNeeds
	}{
		{gtd.Filter{View: gtd.ViewAvailable}, taskmodel.ListNeeds{}},
		{gtd.Filter{View: gtd.ViewAll, Tag: "client:acme"}, taskmodel.ListNeeds{}},
		{gtd.Filter{View: gtd.ViewCompleted}, taskmodel.ListNeeds{ClosedRows: true}},
		{gtd.Filter{View: gtd.ViewAll, Search: "pump"}, taskmodel.ListNeeds{Description: true}},
	} {
		tasks.ListWorkingSet.EXPECT().WorkingSetForLists(mock.Anything, mock.Anything, tc.need).Return(nil, nil).Once()
		_, got, err := svc.ListView(tenant.Set(context.Background(), "u1"), tc.filter)
		require.NoError(t, err)
		assert.Empty(t, got)
	}
}
