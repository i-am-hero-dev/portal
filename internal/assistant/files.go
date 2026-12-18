// Package assistant — files.go: screenshots and files sent with a chat
// message (HERO-126). They are stored as attachments of the task, so they
// stay on the task after the chat, and passed to the runner with the turn.
package assistant

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/assistant/protocol"
	"iamhero.dev/internal/attachment"
	"iamhero.dev/pkg/errx"
)

// MaxFiles and MaxFilesBytes bound one message. The total stays under the
// hub's 6 MB request limit.
const (
	MaxFiles      = 4
	MaxFilesBytes = 5 << 20
)

// Upload is one file of a message, as the browser sent it.
type Upload struct {
	Name string
	Data []byte
}

// FileRef is a stored attachment shown in the conversation.
type FileRef struct {
	ID          bson.ObjectID `bson:"id"`
	Name        string        `bson:"name"`
	ContentType string        `bson:"contentType"`
}

// IsImage says whether the history shows the file as a thumbnail.
func (f FileRef) IsImage() bool { return attachment.KindOf(f.ContentType) == attachment.KindImage }

// FileAdder stores a file on a task (the attachment service).
type FileAdder interface {
	Add(ctx context.Context, taskID bson.ObjectID, name string, data []byte) (*attachment.Attachment, error)
}

// WithFiles enables attachments in the chat; without it files are refused.
func (s *Service) WithFiles(f FileAdder) *Service {
	s.files = f
	return s
}

// checkUploads validates count, size and type before anything is stored,
// so a bad file fails the message with a reason and stores nothing.
func (s *Service) checkUploads(ups []Upload) error {
	if len(ups) == 0 {
		return nil
	}
	if s.files == nil {
		return errx.Validation("attachments are not available here")
	}
	if len(ups) > MaxFiles {
		return errx.Validation(fmt.Sprintf("attach at most %d files to one message", MaxFiles))
	}
	total := 0
	for _, u := range ups {
		total += len(u.Data)
		if err := attachment.Check(u.Name, u.Data); err != nil {
			return err
		}
	}
	if total > MaxFilesBytes {
		return errx.Validation("files of one message must be 5 MB or smaller in total")
	}
	return nil
}

// storeUploads saves the checked files on the task and returns the refs
// for the message and the files for the runner.
func (s *Service) storeUploads(ctx context.Context, taskID bson.ObjectID, ups []Upload) ([]FileRef, []protocol.File, error) {
	refs := make([]FileRef, 0, len(ups))
	wire := make([]protocol.File, 0, len(ups))
	for _, u := range ups {
		a, err := s.files.Add(ctx, taskID, u.Name, u.Data)
		if err != nil {
			return nil, nil, err
		}
		refs = append(refs, FileRef{ID: a.ID, Name: a.Name, ContentType: a.ContentType})
		wire = append(wire, protocol.File{Name: a.Name, Data: u.Data})
	}
	return refs, wire, nil
}
