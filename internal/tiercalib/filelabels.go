package tiercalib

import (
	"context"
	"encoding/json"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	projmodel "iamhero.dev/internal/project/model"
)

// labelFile is the shape of evals/tier-labels.json; only what the page needs.
type labelFile struct {
	ProjectKey string `json:"project_key"`
	Labels     []struct {
		TaskKey string `json:"task_key"`
		Tier    string `json:"tier"`
		Source  string `json:"source"`
	} `json:"labels"`
}

// ProjectReader finds a project by id; the project service does.
type ProjectReader interface {
	GetByID(ctx context.Context, id string) (*projmodel.Project, error)
}

// FileLabels is the Labels source backed by the owner's label file. The file
// names tasks by key only, and keys repeat across tenants (every tenant may
// have a project called HERO), so the labels are served to one tenant's
// project with that key and to nobody else.
type FileLabels struct {
	tenantID   string
	projectKey string
	labels     []Label
	projects   ProjectReader
}

var _ Labels = (*FileLabels)(nil)

// NewFileLabels reads the label file. Only labels the owner gave (source
// "owner") count. tenantID is the tenant the labels belong to; an empty one is
// an error, so a missing setting cannot open the labels to every tenant.
func NewFileLabels(data []byte, tenantID string, projects ProjectReader) (*FileLabels, error) {
	if tenantID == "" {
		return nil, fmt.Errorf("label file: the tenant the labels belong to is required")
	}
	var f labelFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("label file: %w", err)
	}
	if f.ProjectKey == "" {
		return nil, fmt.Errorf("label file: project_key is missing")
	}
	fl := &FileLabels{tenantID: tenantID, projectKey: f.ProjectKey, projects: projects}
	for _, l := range f.Labels {
		if l.Source == "owner" && l.TaskKey != "" && l.Tier != "" {
			fl.labels = append(fl.labels, Label{TaskKey: l.TaskKey, Tier: l.Tier})
		}
	}
	return fl, nil
}

// ForProject returns the labels when the project is the file's project of the
// file's tenant, else none. The tenant is read from the stored project, not
// from the request, so a project of another tenant with the same key gets
// nothing even if it is somehow reached.
func (f *FileLabels) ForProject(ctx context.Context, projectID bson.ObjectID) ([]Label, error) {
	p, err := f.projects.GetByID(ctx, projectID.Hex())
	if err != nil {
		return nil, fmt.Errorf("read project: %w", err)
	}
	if p.TenantID != f.tenantID || p.Key != f.projectKey {
		return nil, nil
	}
	return f.labels, nil
}

// All returns the file's labels, for the predictor's eval run.
func (f *FileLabels) All() []Label { return f.labels }
