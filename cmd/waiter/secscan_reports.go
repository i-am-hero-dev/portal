package main

import (
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/wal"
	walmodel "iamhero.dev/internal/wal/model"
	walsvc "iamhero.dev/internal/wal/service"
	walstore "iamhero.dev/internal/wal/storage"
	"iamhero.dev/pkg/mg"
)

// scanReports writes the reports of the security scans to the WAL of the project.
type scanReports struct {
	keys projectKeys
	wal  wal.Service
}

var _ secscan.Reports = scanReports{}

// newScanReports writes to the WAL of this database.
func newScanReports(ctx context.Context, ses *mg.Session, projects *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger) (scanReports, error) {
	store := walstore.New(ses)
	return scanReportsOver(ctx, store.EnsureIndexes, store, projects, pub, log)
}

// scanReportsOver is the wiring of newScanReports over the two storages. It makes the index
// first: that is what keeps a repeated report out.
func scanReportsOver(ctx context.Context, index func(context.Context) error, store wal.Storage, projects project.BriefReader, pub event.Publisher, log *zap.Logger) (scanReports, error) {
	if err := index(ctx); err != nil {
		return scanReports{}, err
	}
	svc, err := walsvc.New(walsvc.Config{Storage: store, Projects: walsvc.VisibleProjects{Projects: tenantProjects{projects}}, Publisher: pub, Logger: log})
	return scanReports{keys: projectKeys{projects}, wal: svc}, err
}

// Add implements secscan.Reports.
func (s scanReports) Add(ctx context.Context, projectID bson.ObjectID, r *secscan.Report) error {
	key, err := s.keys.ProjectKey(ctx, projectID)
	if err != nil {
		return err
	}
	_, err = s.wal.Append(ctx, &wal.AppendInput{
		ProjectKey: key, Kind: string(walmodel.KindNote), Title: r.Title, Body: r.Body, Author: "Security scan", Key: r.Key,
	})
	return err
}

// tenantProjects lists the projects of the tenant that are not deleted.
type tenantProjects struct {
	store interface {
		BriefByTenant(ctx context.Context) ([]*projectmodel.Project, error)
	}
}

func (t tenantProjects) List(ctx context.Context) ([]*projectmodel.Project, error) {
	return t.store.BriefByTenant(ctx)
}

func scannedPage(baseURL string) func(bson.ObjectID) string {
	return func(projectID bson.ObjectID) string {
		return strings.TrimRight(baseURL, "/") + "/projects/" + projectID.Hex()
	}
}
