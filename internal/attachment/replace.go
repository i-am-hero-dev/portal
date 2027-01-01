package attachment

import (
	"bytes"
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// version says which file is stored: its id, when its upload began, and whether
// it takes the place of the author's other files of that name. The caller then
// removes those with keepLatest.
type version struct {
	id      bson.ObjectID
	at      time.Time
	replace bool
	held    bool // stored for nobody yet, see held.go
}

// Replace stores a file for a task in place of the files of the same name
// the same author attached before. A runner attaches the same screenshots
// and review.md on every check run; without this, a few runs fill the
// task's MaxPerTask and then nothing new is attached at all. Files of the
// same name from someone else (the owner, another runner) are kept.
//
// The old files go only after the new one is stored, so a failed store loses
// nothing. They do not count against the limits, so a task at the cap still
// takes the new one.
func (s *Service) Replace(ctx context.Context, taskID bson.ObjectID, name string, data []byte) (*Attachment, error) {
	// Only a named actor replaces its own files: store writes the stored name
	// as the author (DisplayName returns a name unchanged), so the two match.
	named := actor.FromContext(ctx, tenant.MustGet(ctx)).Name != ""
	a, err := s.storeVersion(ctx, taskID, bson.ObjectID{}, name, data, version{id: bson.NewObjectID(), at: utc.Now(), replace: named})
	if err == nil && named {
		s.keepLatest(ctx, a)
	}
	return a, err
}

// sameName lists the stored files a competes with: of its task, name and author.
func (s *Service) sameName(ctx context.Context, a *Attachment) ([]*Attachment, error) {
	list, err := s.List(ctx, a.TaskID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list, func(b *Attachment) bool { return b.Name != a.Name || b.Author != a.Author }), nil
}

// byAge orders two stored files by the time their upload began, then by id, so
// two uploads at once agree which of them is the later one.
func byAge(a, b *Attachment) int {
	if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
		return c
	}
	return bytes.Compare(a.ID[:], b.ID[:])
}

// keepLatest removes every version of a but the latest, a itself too when a
// later upload was stored before it. Each upload does this after its own record
// is in, so the last one to finish sees them all and exactly one stays. a is
// stored by now, so a failure here is not a failed upload: a file left over
// goes with the next replacement of that name.
func (s *Service) keepLatest(ctx context.Context, a *Attachment) {
	list, err := s.sameName(ctx, a)
	if err != nil || len(list) == 0 {
		return
	}
	s.removeBefore(ctx, list, slices.MaxFunc(list, byAge))
}

func (s *Service) removeBefore(ctx context.Context, list []*Attachment, a *Attachment) {
	for _, b := range list {
		if byAge(b, a) < 0 {
			_, _ = s.Delete(ctx, b.ID.Hex()) //nolint:errcheck // a file left over goes with the next replacement
		}
	}
}

// saveDirect stores a checked upload. The versions before it go at once, so an
// open page that refreshes on the publication does not list them; whether the
// upload itself has to go is decided after it is marked ready (readyDirect).
func (s *Service) saveDirect(ctx context.Context, l *uploadLink, name string, data []byte, v version) (*Attachment, error) {
	a, err := s.storeVersion(ctx, l.TaskID, l.ProjectID, name, data, v)
	if err != nil || !v.replace {
		return a, err
	}
	if list, listErr := s.sameName(ctx, a); listErr == nil {
		s.removeBefore(ctx, list, &Attachment{ID: a.ID, CreatedAt: a.CreatedAt.Truncate(time.Millisecond)}) // as MongoDB keeps it
	}
	return a, nil
}

// directVersion: as in Replace, a later run's file takes the earlier one's
// place. The time a run's upload was prepared orders them; it is the same when
// a check runs again, so an upload that lost to a later one loses again.
func directVersion(l *uploadLink) version {
	v := version{id: l.ID, at: utc.Now(), held: l.Held, replace: l.Run != nil && l.Actor.Name != ""}
	if v.replace {
		v.at = l.Direct.Deadline.Add(-directLease)
	}
	return v
}

// readyDirect says the upload is ready and then cleans up. In this order,
// because the clean-up may remove this very file: a check that stopped between
// the two then only cleans up again, and publishes nothing twice.
func (s *Service) readyDirect(ctx context.Context, in DirectInput, a *Attachment, v version) error {
	if err := s.finishDirect(ctx, in, "ready", ""); err != nil {
		return err
	}
	if v.replace && a != nil {
		s.keepLatest(ctx, a)
	}
	return nil
}

func totalSize(list []*Attachment) int {
	n := 0
	for _, a := range list {
		n += a.Size
	}
	return n
}
