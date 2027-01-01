package refresh_test

import (
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	releasemocks "iamhero.dev/internal/release/mocks"
	"iamhero.dev/internal/release/model"
	servicemocks "iamhero.dev/internal/release/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// records are what the database gives back in one step of a test.
type records struct {
	line      stored
	marks     []model.Mark
	tasks     []*taskmodel.Task
	verdicts  []*taskmodel.Comment
	followUps []*taskmodel.Comment // verdicts on DEMO-2
	alone     []*taskmodel.Comment // verdicts about a commit alone
	reviewed  []bson.ObjectID      // tasks with a verdict about a commit without a task
	handOver  *taskmodel.Comment
	handed    []*taskmodel.Comment
	delivery  []deliverymodel.Delivery
	record    *deliverymodel.Delivery // the one of the task that is asked about
	deployed  []deliverymodel.Delivery
	stepsAt   []model.Step // of the commit that is asked about
	tag       *model.Step
	deploy    *model.Step
	running   string
}

// stored is the line as kept, nil when the project has none.
type stored struct{ *model.Line }

func (l stored) returnedBy(m *releasemocks.Lines) {
	if l.Line == nil {
		m.EXPECT().Get(mock.Anything, mock.Anything).Return(nil, release.ErrNotFound).Maybe()
		return
	}
	m.EXPECT().Get(mock.Anything, project).Return(l.Line, nil).Maybe()
}

func (r *records) marksReturnedBy(m *releasemocks.Marks) {
	m.EXPECT().Open(mock.Anything, project, mock.Anything).Return(r.marks, nil).Maybe()
}

func (r *records) stepsReturnedBy(m *releasemocks.Steps) {
	m.EXPECT().Of(mock.Anything, project, mock.Anything).Return(r.stepsAt, nil).Maybe()
	m.EXPECT().Last(mock.Anything, project, model.StepTag).Return(r.tag, nil).Maybe()
	m.EXPECT().Last(mock.Anything, project, model.StepDeploy).Return(r.deploy, nil).Maybe()
}

func (r *records) tasksMock(t *testing.T) *servicemocks.Tasks {
	m := servicemocks.NewTasks(t)
	m.EXPECT().NamesByKeys(mock.Anything, mock.Anything).Return(r.tasks, nil).Maybe()
	m.EXPECT().NamesByIDs(mock.Anything, r.reviewed).Return(r.tasks, nil).Maybe()
	return m
}

func (r *records) verdictsMock(t *testing.T) *servicemocks.Verdicts {
	m, any := servicemocks.NewVerdicts(t), mock.Anything
	m.EXPECT().Verdicts(any, []bson.ObjectID{taskIDs["DEMO-2"]}).Return(r.followUps, nil).Maybe()
	m.EXPECT().Verdicts(any, any).Return(r.verdicts, nil).Maybe()
	m.EXPECT().CommitVerdicts(any, any).Return(r.alone, nil).Maybe()
	m.EXPECT().ReviewedAt(any, any, any).Return(r.reviewed, nil).Maybe()
	m.EXPECT().LastHandOver(any, any).Return(r.handOver, nil).Maybe()
	m.EXPECT().HandedOver(any, any).Return(r.handed, nil).Maybe()
	return m
}

func (r *records) deliveriesMock(t *testing.T) *servicemocks.Deliveries {
	m, any := servicemocks.NewDeliveries(t), mock.Anything
	if r.record == nil {
		m.EXPECT().Find(any, any).Return(nil, delivery.ErrNotFound).Maybe()
	} else {
		m.EXPECT().Find(any, r.record.TaskID).Return(r.record, nil).Maybe()
		// No record here has a pull request that waits for a deploy.
		m.EXPECT().DeployedRepos(any, r.record.ProjectID, []string(nil)).Return(nil, nil).Maybe()
	}
	m.EXPECT().WithHead(any, any).Return(r.delivery, nil).Maybe()
	m.EXPECT().HoldingAny(any, any).Return(r.delivery, nil).Maybe()
	m.EXPECT().WithCommits(any, any).Return(r.delivery, nil).Maybe()
	m.EXPECT().PullsWithCommits(any, any).Return(r.delivery, nil).Maybe()
	m.EXPECT().PullsByTasks(any, any).Return(nil, nil).Maybe()
	m.EXPECT().WithOpenPRs(any, project).Return(r.delivery, nil).Maybe()
	m.EXPECT().DeployedAs(any, project, deliverymodel.EnvProduction, any).Return(r.deployed, nil).Maybe()
	return m
}
