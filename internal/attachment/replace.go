package attachment

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// Replace stores a file for a task in place of the files of the same name
// the same author attached before. A runner attaches the same screenshots
// and review.md on every check run; without this, a few runs fill the
// task's MaxPerTask and then nothing new is attached at all. Files of the
// same name from someone else (the owner, another runner) are kept. The
// old files go first, so a task at the cap still takes the new one.
func (s *Service) Replace(ctx context.Context, taskID bson.ObjectID, name string, data []byte) (*Attachment, error) {
	_, ext, err := validate(name, data)
	if err != nil {
		return nil, err
	}
	// Only a named actor replaces its own files: store writes the stored name
	// as the author (DisplayName returns a name unchanged), so the two match.
	who := actor.FromContext(ctx, tenant.MustGet(ctx)).Name
	clean := cleanName(name, ext)
	list, err := s.List(ctx, taskID)
	if err != nil {
		return nil, err
	}
	for _, a := range list {
		if a.Name == clean && a.Author == who && who != "" {
			if _, err := s.Delete(ctx, a.ID.Hex()); err != nil {
				return nil, err
			}
		}
	}
	return s.Add(ctx, taskID, name, data)
}
