package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// VerifyTemplateStorage keeps the owner's own verify templates in
// "verify_templates" (HERO-285): one row per tenant, project and name; an
// empty project is the owner's private template, a project key makes it a
// project template (HERO-286). The shared (built-in) templates are not
// stored; proto.MergeVerifyTemplates lays these rows over them.
type VerifyTemplateStorage struct {
	coll *mongo.Collection
}

// verifyTemplateDoc is the stored row.
type verifyTemplateDoc struct {
	TenantID string   `bson:"tenantID"`
	Project  string   `bson:"project,omitempty"` // "" = private
	Name     string   `bson:"name"`
	Version  int      `bson:"version"`
	Image    string   `bson:"image"`
	Commands []string `bson:"commands"`
	Secrets  []string `bson:"secrets,omitempty"`
	Hosts    []string `bson:"hosts,omitempty"`
}

// NewVerifyTemplateStorage creates the storage.
func NewVerifyTemplateStorage(session *mg.Session) *VerifyTemplateStorage {
	return &VerifyTemplateStorage{coll: session.Collection("verify_templates")}
}

// Put saves a template of the request's tenant and bumps its version, so a
// runner's log shows which change it ran with. The version starts one past
// the built-in of the same name, so "go@v2" is never mistaken for the
// built-in go@v1.
func (s *VerifyTemplateStorage) Put(ctx context.Context, project string, t *proto.VerifyTemplate) (int, error) {
	name := t.Name
	base := 0
	shared := proto.BuiltinVerifyTemplates()
	for i := range shared {
		if shared[i].Name == name {
			base = shared[i].Version
		}
	}
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "name", Value: name}, projectFilter(project)})
	var doc verifyTemplateDoc
	err := s.coll.FindOneAndUpdate(ctx, filter, bson.D{
		{Key: "$set", Value: bson.D{{Key: fieldProject, Value: project}, {Key: "image", Value: t.Image}, {Key: "commands", Value: t.Commands}, {Key: "secrets", Value: t.Secrets}, {Key: "hosts", Value: t.Hosts}, {Key: "updatedAt", Value: utc.Now()}}},
		{Key: "$inc", Value: bson.D{{Key: "version", Value: 1}}},
	}, options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)).Decode(&doc)
	if err != nil {
		return 0, fmt.Errorf("put verify template: %w", err)
	}
	if doc.Version <= base { // first save of a name a built-in has
		if _, err = s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "version", Value: base + 1}}}}); err != nil {
			return 0, fmt.Errorf("version verify template: %w", err)
		}
		doc.Version = base + 1
	}
	return doc.Version, nil
}

// Delete removes the tenant's own template (the built-in, if any, is back).
func (s *VerifyTemplateStorage) Delete(ctx context.Context, project, name string) error {
	if _, err := s.coll.DeleteOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "name", Value: name}, projectFilter(project)})); err != nil {
		return fmt.Errorf("delete verify template: %w", err)
	}
	return nil
}

// List returns the templates a task of project sees: the shared built-ins,
// the owner's private ones over them, the project's over those (project ""
// = private and shared only).
func (s *VerifyTemplateStorage) List(ctx context.Context, project string) ([]proto.VerifyTemplate, error) {
	levels := bson.A{"", nil}
	if project != "" {
		levels = append(levels, project)
	}
	// Sorted so private rows come before project rows: the merge lets the
	// later row of a name win.
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldProject, Value: bson.D{{Key: "$in", Value: levels}}}}),
		options.Find().SetSort(bson.D{{Key: fieldProject, Value: 1}, {Key: "name", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("list verify templates: %w", err)
	}
	var docs []verifyTemplateDoc
	if err = cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("decode verify templates: %w", err)
	}
	own := make([]proto.VerifyTemplate, 0, len(docs))
	for i := range docs {
		d := &docs[i]
		level := proto.LevelPrivate
		if d.Project != "" {
			level = proto.LevelProject
		}
		own = append(own, proto.VerifyTemplate{Name: d.Name, Version: d.Version, Image: d.Image, Commands: d.Commands, Level: level, Project: d.Project, Secrets: d.Secrets, Hosts: d.Hosts})
	}
	return proto.MergeVerifyTemplates(own), nil
}

// EnsureIndexes: one row per tenant and name.
func (s *VerifyTemplateStorage) EnsureIndexes(ctx context.Context) error {
	// Rows saved before HERO-286 have no project field: give them "" so the
	// unique index below sees one value for the private level, not two
	// (missing and "") that could hold the same name twice.
	if _, err := s.coll.UpdateMany(ctx, bson.D{{Key: fieldProject, Value: bson.D{{Key: "$exists", Value: false}}}},
		bson.D{{Key: "$set", Value: bson.D{{Key: fieldProject, Value: ""}}}}); err != nil {
		return fmt.Errorf("normalise verify template rows: %w", err)
	}
	// Create the new index before dropping the HERO-285 one (one row per
	// tenant and name, which would refuse a project template named like a
	// private one), so there is no moment without a unique index.
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldProject, Value: 1}, {Key: "name", Value: 1}}, Options: options.Index().SetUnique(true)},
	}); err != nil {
		return fmt.Errorf("ensure verify template indexes: %w", err)
	}
	if err := s.coll.Indexes().DropOne(ctx, "tenantID_1_name_1"); err != nil && !isIndexNotFound(err) {
		return fmt.Errorf("drop old verify template index: %w", err)
	}
	return nil
}

// fieldProject is the level field: "" = private, else a project key.
const fieldProject = "project"

// projectFilter matches the private level (rows saved before HERO-286 have
// no project field) or one project.
func projectFilter(project string) bson.E {
	if project == "" {
		return bson.E{Key: fieldProject, Value: bson.D{{Key: "$in", Value: bson.A{"", nil}}}}
	}
	return bson.E{Key: fieldProject, Value: project}
}

// isIndexNotFound: dropping an index that is not there (a fresh database).
func isIndexNotFound(err error) bool {
	var ce mongo.CommandError
	return errors.As(err, &ce) && (ce.Code == 27 || ce.Name == "IndexNotFound" || ce.Code == 26)
}
