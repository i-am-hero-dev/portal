package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/wal"
	walmocks "iamhero.dev/internal/wal/mocks"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// The report goes to the project of the id under its key, which keeps a repeated one out
// (TestAppend_OneKeyAtTheSameMoment of the WAL storage), and to no project that is gone or of another
// tenant.
func TestScanReports_Add(t *testing.T) {
	ctx, id, now := t.Context(), bson.NewObjectID(), utc.Now()
	report := &secscan.Report{Key: "k", Title: "Security scan: complete", Body: "b"}

	projects, entries := projectmocks.NewStorage(t), walmocks.NewService(t)
	projects.EXPECT().FindByID(ctx, id).Return(&projectmodel.Project{Key: "DEMO"}, nil)
	entries.EXPECT().Append(ctx, &wal.AppendInput{ProjectKey: "DEMO", Kind: "NOTE", Title: report.Title, Body: "b", Author: "Security scan", Key: "k"}).Return(nil, nil).Once()
	require.NoError(t, scanReports{keys: projectKeys{projects}, wal: entries}.Add(ctx, id, report))

	for name, c := range map[string]struct {
		p   *projectmodel.Project
		err error
	}{
		"of another tenant": {nil, project.ErrProjectNotFound},
		"deleted":           {&projectmodel.Project{Key: "DEMO", DeletedAt: &now}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			projects := projectmocks.NewStorage(t)
			projects.EXPECT().FindByID(mock.Anything, id).Return(c.p, c.err)
			err := scanReports{keys: projectKeys{projects}, wal: walmocks.NewService(t)}.Add(ctx, id, report)
			assert.Equal(t, 404, errx.HTTPStatus(err))
		})
	}
	assert.Equal(t, "https://example.com/projects/"+id.Hex(), scannedPage("https://example.com/")(id))
}
